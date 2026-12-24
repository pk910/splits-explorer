package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

// S3Config is the resolved configuration of an S3 store.
type S3Config struct {
	Endpoint  string
	Region    string
	Bucket    string
	Prefix    string
	PathStyle bool

	AccessKey string
	SecretKey string

	// WritesPerSecond and ReadsPerSecond bound the request rate. Values that
	// are not positive disable the limit.
	WritesPerSecond float64
	ReadsPerSecond  float64
	// ConditionalWrites sends If-Match for PutOptions.IfVersion.
	ConditionalWrites bool

	// MaxAttempts is the number of tries per request; 0 means 8.
	MaxAttempts int
	// HTTPClient replaces the default client (tests).
	HTTPClient *http.Client
}

const (
	s3DefaultAttempts = 8
	s3MaxBody         = 1 << 30
	s3BackoffBase     = 200 * time.Millisecond
	s3BackoffMax      = 10 * time.Second
)

// S3Error is an error answer of the S3 API.
type S3Error struct {
	Status  int
	Code    string
	Message string
	Op      string
	Key     string
	// RetryAfter is the Retry-After header of the answer, if any.
	RetryAfter string
}

func (e *S3Error) Error() string {
	return fmt.Sprintf("store: s3 %s %s: status %d %s: %s", e.Op, e.Key, e.Status, e.Code, e.Message)
}

// ObjectInfo is what a HEAD request tells about an object.
type ObjectInfo struct {
	Size         int64
	Version      string
	CacheControl string
	ContentType  string
}

// S3 is a store in an S3-compatible bucket, with its own minimal client:
// GET, PUT, HEAD, DELETE and list, signed with Signature Version 4.
type S3 struct {
	log    logrus.FieldLogger
	cfg    S3Config
	client *http.Client

	scheme string
	host   string
	base   string // path in front of every key: "/" or "/bucket/"

	writes *limiter
	reads  *limiter

	// retries counts the requests that were sent again; signatures those
	// among them the bucket had refused as wrongly signed.
	retries, signatures atomic.Uint64
}

var _ Store = (*S3)(nil)

// Retries returns how many requests were sent again since the start, and
// how many of those because the bucket refused a signature. A few are what
// a bucket does; a number that keeps growing says the bucket is in trouble
// or the keys or the clock are wrong.
func (s *S3) Retries() (all, signatures uint64) {
	return s.retries.Load(), s.signatures.Load()
}

// S3Of returns the bucket behind a store, looking through a cache in front
// of it; nil for a store that is none.
func S3Of(st Store) *S3 {
	for {
		switch typed := st.(type) {
		case *Cached:
			st = typed.backing
		case *S3:
			return typed
		default:
			return nil
		}
	}
}

// NewS3 returns a store for the configured bucket. It does not talk to the
// bucket.
func NewS3(_ context.Context, log logrus.FieldLogger, cfg *S3Config) (*S3, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	endpoint, err := url.Parse(cfg.Endpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return nil, errors.New("store: s3 endpoint must be an http(s) URL")
	}

	s := &S3{
		log:    log.WithField("package", "store").WithField("bucket", cfg.Bucket),
		cfg:    *cfg,
		client: cfg.HTTPClient,
		scheme: endpoint.Scheme,
		writes: newLimiter(cfg.WritesPerSecond),
		reads:  newLimiter(cfg.ReadsPerSecond),
	}

	if cfg.PathStyle {
		s.host = endpoint.Host
		s.base = "/" + cfg.Bucket + "/"
	} else {
		s.host = cfg.Bucket + "." + endpoint.Host
		s.base = "/"
	}

	if s.cfg.MaxAttempts <= 0 {
		s.cfg.MaxAttempts = s3DefaultAttempts
	}

	if s.client == nil {
		s.client = &http.Client{
			Timeout: 2 * time.Minute,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
				MaxIdleConns:          256,
				MaxIdleConnsPerHost:   256,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 20 * time.Second,
			},
		}
	}

	return s, nil
}

// Capabilities reports what the backend supports.
func (s *S3) Capabilities() Capabilities {
	return Capabilities{
		ConditionalPut: s.cfg.ConditionalWrites,
		CacheControl:   true,
		PublicACL:      true,
	}
}

// URL returns the unsigned URL of a key, as an anonymous reader would use it.
func (s *S3) URL(key string) string {
	return s.scheme + "://" + s.host + uriEncode(s.base+s.cfg.Prefix+key, true)
}

type s3Request struct {
	op      string
	method  string
	key     string // object key without the store prefix; empty for bucket requests
	query   string // already encoded
	headers map[string]string
	body    []byte
	write   bool
}

type s3Response struct {
	status int
	header http.Header
	body   []byte
}

// do sends a request, retrying on network errors, 5xx and 429 with
// exponential backoff. Statuses listed in accept are returned; everything
// else becomes an *S3Error.
func (s *S3) do(ctx context.Context, r s3Request, accept ...int) (*s3Response, error) {
	path := s.base
	if r.key != "" {
		path += s.cfg.Prefix + r.key
	}

	target := url.URL{
		Scheme:   s.scheme,
		Host:     s.host,
		Path:     path,
		RawPath:  uriEncode(path, true),
		RawQuery: r.query,
	}

	payloadHash := emptyPayloadHash

	if r.body != nil {
		sum := sha256.Sum256(r.body)
		payloadHash = hex.EncodeToString(sum[:])
	}

	var lastErr error

	for attempt := 1; attempt <= s.cfg.MaxAttempts; attempt++ {
		lim := s.reads
		if r.write {
			lim = s.writes
		}

		if err := lim.Wait(ctx); err != nil {
			return nil, err
		}

		resp, retryAfter, err := s.send(ctx, r, &target, payloadHash)
		if err == nil {
			for _, status := range accept {
				if resp.status == status {
					return resp, nil
				}
			}

			refused := parseS3Error(r, resp)
			err = refused

			if !retryableStatus(resp.status) && !refusedSignature(refused) {
				return nil, err
			}

			if refusedSignature(refused) {
				s.signatures.Add(1)
			}
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		lastErr = err

		if attempt == s.cfg.MaxAttempts {
			break
		}

		s.retries.Add(1)

		delay := backoff(attempt)
		if retryAfter > delay {
			delay = retryAfter
		}

		s.log.WithFields(logrus.Fields{
			"op":      r.op,
			"attempt": attempt,
			"delay":   delay.String(),
		}).WithError(err).Debug("s3 request failed, retrying")

		timer := time.NewTimer(delay)

		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()

			return nil, ctx.Err()
		}
	}

	return nil, fmt.Errorf("store: s3 %s %s: giving up after %d attempts: %w",
		r.op, r.key, s.cfg.MaxAttempts, lastErr)
}

func (s *S3) send(
	ctx context.Context,
	r s3Request,
	target *url.URL,
	payloadHash string,
) (*s3Response, time.Duration, error) {
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body)
	}

	req, err := http.NewRequestWithContext(ctx, r.method, target.String(), body)
	if err != nil {
		return nil, 0, fmt.Errorf("store: s3 %s: build request: %w", r.op, err)
	}

	// NewRequest re-parses the URL; make sure the exact encoding survives.
	req.URL.Path = target.Path
	req.URL.RawPath = target.RawPath

	for name, value := range r.headers {
		req.Header.Set(name, value)
	}

	signV4(req, s.cfg.AccessKey, s.cfg.SecretKey, s.cfg.Region, payloadHash, time.Now())

	resp, err := s.client.Do(req)
	if err != nil {
		// url.Error carries the URL, which holds no secret: credentials
		// travel in headers only.
		return nil, 0, fmt.Errorf("store: s3 %s %s: %w", r.op, r.key, err)
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, s3MaxBody))
	if err != nil {
		return nil, 0, fmt.Errorf("store: s3 %s %s: read response: %w", r.op, r.key, err)
	}

	var retryAfter time.Duration

	if seconds, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && seconds > 0 {
		retryAfter = min(time.Duration(seconds)*time.Second, 60*time.Second)
	}

	return &s3Response{status: resp.StatusCode, header: resp.Header, body: data}, retryAfter, nil
}

// refusedSignature reports whether the bucket turned a request away as
// wrongly signed. A request is signed anew for every attempt, with nothing
// shared between requests, and buckets answer this way now and then to
// requests that are signed correctly, several at a time and then no more.
// So it is tried again like a failure of the bucket; wrong keys end the
// same way after the last attempt.
func refusedSignature(err error) bool {
	var refused *S3Error

	return errors.As(err, &refused) && refused.Status == http.StatusForbidden &&
		refused.Code == "SignatureDoesNotMatch"
}

func retryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func backoff(attempt int) time.Duration {
	delay := s3BackoffBase << (attempt - 1)
	if delay > s3BackoffMax || delay <= 0 {
		delay = s3BackoffMax
	}

	// Full jitter on the upper half keeps parallel writers from retrying in
	// lockstep.
	return delay/2 + time.Duration(rand.Int64N(int64(delay/2)+1))
}

func parseS3Error(r s3Request, resp *s3Response) error {
	out := &S3Error{
		Status: resp.status, Op: r.op, Key: r.key,
		RetryAfter: resp.header.Get("Retry-After"),
	}

	var parsed struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}

	if xml.Unmarshal(resp.body, &parsed) == nil {
		out.Code = parsed.Code
		out.Message = parsed.Message
	}

	return out
}

// Get returns an object and its version (the ETag), or ErrNotFound.
func (s *S3) Get(ctx context.Context, key string) ([]byte, string, error) {
	resp, err := s.do(ctx, s3Request{op: "GET", method: http.MethodGet, key: key},
		http.StatusOK, http.StatusNotFound)
	if err != nil {
		return nil, "", err
	}

	if resp.status == http.StatusNotFound {
		return nil, "", fmt.Errorf("%w: %s", ErrNotFound, key)
	}

	return resp.body, resp.header.Get("ETag"), nil
}

// Head returns the metadata of an object, or ErrNotFound.
func (s *S3) Head(ctx context.Context, key string) (ObjectInfo, error) {
	resp, err := s.do(ctx, s3Request{op: "HEAD", method: http.MethodHead, key: key},
		http.StatusOK, http.StatusNotFound)
	if err != nil {
		return ObjectInfo{}, err
	}

	if resp.status == http.StatusNotFound {
		return ObjectInfo{}, fmt.Errorf("%w: %s", ErrNotFound, key)
	}

	size, _ := strconv.ParseInt(resp.header.Get("Content-Length"), 10, 64)

	return ObjectInfo{
		Size:         size,
		Version:      resp.header.Get("ETag"),
		CacheControl: resp.header.Get("Cache-Control"),
		ContentType:  resp.header.Get("Content-Type"),
	}, nil
}

// Put writes an object and returns its new version (the ETag).
func (s *S3) Put(ctx context.Context, key string, data []byte, opts PutOptions) (string, error) {
	headers := map[string]string{"Content-Type": "application/octet-stream"}

	if opts.CacheControl != "" {
		headers["Cache-Control"] = opts.CacheControl
	}

	if opts.Public {
		headers["X-Amz-Acl"] = "public-read"
	}

	if opts.IfVersion != "" && s.cfg.ConditionalWrites {
		headers["If-Match"] = opts.IfVersion
	}

	if data == nil {
		data = []byte{}
	}

	resp, err := s.do(ctx, s3Request{
		op: "PUT", method: http.MethodPut, key: key, headers: headers, body: data, write: true,
	}, http.StatusOK, http.StatusPreconditionFailed)
	if err != nil {
		return "", err
	}

	if resp.status == http.StatusPreconditionFailed {
		return "", fmt.Errorf("%w: %s", ErrVersionMismatch, key)
	}

	return resp.header.Get("ETag"), nil
}

// Delete removes an object. Deleting a missing object is not an error.
func (s *S3) Delete(ctx context.Context, key string) error {
	_, err := s.do(ctx, s3Request{op: "DELETE", method: http.MethodDelete, key: key, write: true},
		http.StatusNoContent, http.StatusOK, http.StatusNotFound)

	return err
}

type listResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key string `xml:"Key"`
	} `xml:"Contents"`
}

// List calls fn for every key that starts with prefix, in ascending order.
func (s *S3) List(ctx context.Context, prefix string, fn func(key string) error) error {
	token := ""

	for {
		query := "list-type=2&max-keys=1000&prefix=" + uriEncode(s.cfg.Prefix+prefix, false)
		if token != "" {
			query += "&continuation-token=" + uriEncode(token, false)
		}

		resp, err := s.do(ctx, s3Request{op: "LIST", method: http.MethodGet, query: query},
			http.StatusOK)
		if err != nil {
			return err
		}

		var page listResult
		if err := xml.Unmarshal(resp.body, &page); err != nil {
			return fmt.Errorf("store: s3 LIST: parse answer: %w", err)
		}

		for _, item := range page.Contents {
			key, ok := strings.CutPrefix(item.Key, s.cfg.Prefix)
			if !ok {
				continue
			}

			if err := fn(key); err != nil {
				return err
			}
		}

		if !page.IsTruncated || page.NextContinuationToken == "" {
			return nil
		}

		token = page.NextContinuationToken
	}
}

// Versioning states of a bucket.
const (
	VersioningOff       = "off"
	VersioningEnabled   = "enabled"
	VersioningSuspended = "suspended"
)

// Versioning returns the versioning state of the bucket. Heads are rewritten
// constantly, so the indexer must not write to a bucket that keeps versions.
func (s *S3) Versioning(ctx context.Context) (string, error) {
	resp, err := s.do(ctx, s3Request{op: "GET versioning", method: http.MethodGet, query: "versioning="},
		http.StatusOK)
	if err != nil {
		return "", err
	}

	var parsed struct {
		Status string `xml:"Status"`
	}

	if err := xml.Unmarshal(resp.body, &parsed); err != nil {
		return "", fmt.Errorf("store: s3 versioning: parse answer: %w", err)
	}

	switch parsed.Status {
	case "":
		return VersioningOff, nil
	case "Enabled":
		return VersioningEnabled, nil
	case "Suspended":
		return VersioningSuspended, nil
	default:
		return "", fmt.Errorf("store: s3 versioning: unknown status %q", parsed.Status)
	}
}

// CheckWritable refuses a store whose bucket keeps object versions. Stores
// that are not S3 buckets pass.
func CheckWritable(ctx context.Context, st Store) error {
	for {
		switch typed := st.(type) {
		case *Cached:
			st = typed.backing

			continue
		case *S3:
			state, err := typed.Versioning(ctx)
			if err != nil {
				return fmt.Errorf("store: cannot read bucket versioning: %w", err)
			}

			if state == VersioningEnabled {
				return errors.New("store: bucket versioning is enabled; refusing to write " +
					"(every head rewrite would be kept and billed)")
			}

			if state == VersioningSuspended {
				typed.log.Warn("bucket versioning is suspended: old versions may still be stored")
			}
		}

		return nil
	}
}
