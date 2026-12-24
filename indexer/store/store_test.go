package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func quietLog() logrus.FieldLogger {
	log := logrus.New()
	log.SetOutput(io.Discard)

	return log
}

// fakeS3 is a path-style S3 endpoint that keeps objects in memory.
type fakeS3 struct {
	t      *testing.T
	bucket string

	mu       sync.Mutex
	objects  map[string][]byte
	cache    map[string]string
	acl      map[string]string
	requests []string
	// fail returns a status to answer with instead of serving, or 0.
	fail func(r *http.Request) int
	// forbidden is the error code of a 403 that fail asks for.
	forbidden string
	// pageSize of list answers.
	pageSize int
}

func newFakeS3(t *testing.T) (*fakeS3, *httptest.Server) {
	t.Helper()

	f := &fakeS3{
		t:        t,
		bucket:   "test-bucket",
		objects:  make(map[string][]byte, 16),
		cache:    make(map[string]string, 16),
		acl:      make(map[string]string, 16),
		pageSize: 1000,
	}

	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	return f, srv
}

func etagOf(data []byte) string {
	return fmt.Sprintf("%q", fsVersion(data))
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())

	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") {
		http.Error(w, "<Error><Code>AccessDenied</Code></Error>", http.StatusForbidden)

		return
	}

	if f.fail != nil {
		if status := f.fail(r); status != 0 {
			code := "SlowDown"
			if status == http.StatusForbidden {
				code = f.forbidden
			}

			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code><Message>refused</Message></Error>", code)

			return
		}
	}

	key, ok := strings.CutPrefix(r.URL.Path, "/"+f.bucket+"/")
	if !ok {
		http.Error(w, "<Error><Code>NoSuchBucket</Code></Error>", http.StatusNotFound)

		return
	}

	if key == "" {
		f.serveBucket(w, r)

		return
	}

	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)

		if want := r.Header.Get("If-Match"); want != "" {
			current, exists := f.objects[key]
			if !exists || etagOf(current) != want {
				http.Error(w, "<Error><Code>PreconditionFailed</Code></Error>",
					http.StatusPreconditionFailed)

				return
			}
		}

		f.objects[key] = body
		f.cache[key] = r.Header.Get("Cache-Control")
		f.acl[key] = r.Header.Get("X-Amz-Acl")
		w.Header().Set("ETag", etagOf(body))
	case http.MethodGet, http.MethodHead:
		body, exists := f.objects[key]
		if !exists {
			http.Error(w, "<Error><Code>NoSuchKey</Code><Message>no such key</Message></Error>",
				http.StatusNotFound)

			return
		}

		w.Header().Set("ETag", etagOf(body))
		w.Header().Set("Cache-Control", f.cache[key])
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))

		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	case http.MethodDelete:
		delete(f.objects, key)
		delete(f.cache, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeS3) serveBucket(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	if _, ok := query["versioning"]; ok {
		_, _ = io.WriteString(w, `<VersioningConfiguration/>`)

		return
	}

	keys := make([]string, 0, len(f.objects))
	for key := range f.objects {
		if strings.HasPrefix(key, query.Get("prefix")) && key > query.Get("continuation-token") {
			keys = append(keys, key)
		}
	}

	sort.Strings(keys)

	truncated := len(keys) > f.pageSize
	if truncated {
		keys = keys[:f.pageSize]
	}

	var out strings.Builder

	out.WriteString("<ListBucketResult>")
	fmt.Fprintf(&out, "<IsTruncated>%t</IsTruncated>", truncated)

	if truncated {
		fmt.Fprintf(&out, "<NextContinuationToken>%s</NextContinuationToken>", keys[len(keys)-1])
	}

	for _, key := range keys {
		fmt.Fprintf(&out, "<Contents><Key>%s</Key></Contents>", key)
	}

	out.WriteString("</ListBucketResult>")
	_, _ = io.WriteString(w, out.String())
}

func newTestS3(t *testing.T, srv *httptest.Server, mutate func(*S3Config)) *S3 {
	t.Helper()

	cfg := &S3Config{
		Endpoint:          srv.URL,
		Region:            "test-region",
		Bucket:            "test-bucket",
		Prefix:            "pre/",
		PathStyle:         true,
		AccessKey:         "AK",
		SecretKey:         "SK",
		ConditionalWrites: true,
	}
	if mutate != nil {
		mutate(cfg)
	}

	st, err := NewS3(context.Background(), quietLog(), cfg)
	require.NoError(t, err)

	return st
}

func listKeys(t *testing.T, st Store, prefix string) []string {
	t.Helper()

	keys := make([]string, 0, 8)

	require.NoError(t, st.List(context.Background(), prefix, func(key string) error {
		keys = append(keys, key)

		return nil
	}))

	return keys
}

// testContract runs the behaviour every backend must show.
func testContract(t *testing.T, st Store) {
	t.Helper()

	ctx := context.Background()

	_, _, err := st.Get(ctx, "v1/1/a/aa")
	require.ErrorIs(t, err, ErrNotFound)

	// A key that is a prefix of other keys, as heads are of their chunks.
	keys := []string{
		"v1/1/a/aa",
		"v1/1/a/aa/e/0",
		"v1/1/a/aa/e/1",
		"v1/1/a/ab",
		"v1/1/x/cursor",
		"v1/10/a/aa",
		"v1/status",
	}

	versions := make(map[string]string, len(keys))

	for i := len(keys) - 1; i >= 0; i-- {
		version, putErr := st.Put(ctx, keys[i], []byte("data of "+keys[i]),
			PutOptions{CacheControl: CacheFile})
		require.NoError(t, putErr)
		require.NotEmpty(t, version)

		versions[keys[i]] = version
	}

	for _, key := range keys {
		data, version, getErr := st.Get(ctx, key)
		require.NoError(t, getErr)
		assert.Equal(t, "data of "+key, string(data))
		assert.Equal(t, versions[key], version)
	}

	assert.Equal(t, keys, listKeys(t, st, ""))
	assert.Equal(t, keys[:4], listKeys(t, st, "v1/1/a/"))
	assert.Equal(t, keys[:3], listKeys(t, st, "v1/1/a/aa"))
	assert.Equal(t, keys[1:3], listKeys(t, st, "v1/1/a/aa/"))
	assert.Equal(t, keys[:6], listKeys(t, st, "v1/1"))
	assert.Empty(t, listKeys(t, st, "v1/2/"))

	// Overwrite changes the version.
	version, err := st.Put(ctx, "v1/1/x/cursor", []byte("new"), PutOptions{})
	require.NoError(t, err)
	assert.NotEqual(t, versions["v1/1/x/cursor"], version)

	if st.Capabilities().ConditionalPut {
		_, err = st.Put(ctx, "v1/1/x/cursor", []byte("x"),
			PutOptions{IfVersion: versions["v1/1/x/cursor"]})
		require.ErrorIs(t, err, ErrVersionMismatch)

		_, err = st.Put(ctx, "v1/1/x/cursor", []byte("newer"), PutOptions{IfVersion: version})
		require.NoError(t, err)

		data, _, getErr := st.Get(ctx, "v1/1/x/cursor")
		require.NoError(t, getErr)
		assert.Equal(t, "newer", string(data))
	}

	// An empty object is an object.
	_, err = st.Put(ctx, "v1/empty", nil, PutOptions{})
	require.NoError(t, err)

	data, _, err := st.Get(ctx, "v1/empty")
	require.NoError(t, err)
	assert.Empty(t, data)

	require.NoError(t, st.Delete(ctx, "v1/1/a/aa"))
	require.NoError(t, st.Delete(ctx, "v1/1/a/aa"), "deleting twice is fine")

	_, _, err = st.Get(ctx, "v1/1/a/aa")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Equal(t, keys[1:3], listKeys(t, st, "v1/1/a/aa"), "chunks outlive their head")

	stop := errors.New("stop")
	err = st.List(ctx, "", func(string) error { return stop })
	require.ErrorIs(t, err, stop)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()

	_, _, err = st.Get(cancelled, "v1/status")
	require.ErrorIs(t, err, context.Canceled)
}

func TestFSContract(t *testing.T) {
	st, err := NewFS(t.TempDir())
	require.NoError(t, err)
	testContract(t, st)
}

func TestS3Contract(t *testing.T) {
	fake, srv := newFakeS3(t)
	fake.pageSize = 3 // force paging
	testContract(t, newTestS3(t, srv, nil))
}

func TestCachedContract(t *testing.T) {
	backing, err := NewFS(t.TempDir())
	require.NoError(t, err)

	st, err := NewCached(context.Background(), backing, t.TempDir(), 1<<20, nil)
	require.NoError(t, err)
	testContract(t, st)
}

func TestFSRejectsBadKeys(t *testing.T) {
	st, err := NewFS(t.TempDir())
	require.NoError(t, err)

	for _, key := range []string{"", "/a", "a/", "a//b", "a/../b", "./a", "a/.tmp-1"} {
		_, err := st.Put(context.Background(), key, []byte("x"), PutOptions{})
		require.Error(t, err, "key %q", key)
	}
}

func TestFSLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()

	st, err := NewFS(dir)
	require.NoError(t, err)

	_, err = st.Put(context.Background(), "v1/1/a/aa", []byte("x"), PutOptions{})
	require.NoError(t, err)

	// A stray temp file of a crashed writer is not listed.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "v1", "1", "a", ".tmp-9-9"), []byte("y"), 0o644))
	assert.Equal(t, []string{"v1/1/a/aa"}, listKeys(t, st, ""))
}

// The proxy caches by the Cache-Control the indexer sets, so every PUT must
// carry the value it was given.
func TestS3SetsCacheControl(t *testing.T) {
	fake, srv := newFakeS3(t)
	st := newTestS3(t, srv, nil)
	ctx := context.Background()

	classes := map[string]string{
		"v1/1/a/aa":     CacheFile,
		"v1/1/a/aa/e/0": CacheSealed,
		"v1/status":     CacheStatus,
	}

	for key, class := range classes {
		_, err := st.Put(ctx, key, []byte("x"), PutOptions{CacheControl: class})
		require.NoError(t, err)

		info, err := st.Head(ctx, key)
		require.NoError(t, err)
		assert.Equal(t, class, info.CacheControl, key)
		assert.Equal(t, int64(1), info.Size)
	}

	_, err := st.Head(ctx, "v1/none")
	require.ErrorIs(t, err, ErrNotFound)
	assert.True(t, st.Capabilities().CacheControl)

	fake.mu.Lock()
	defer fake.mu.Unlock()

	assert.Equal(t, CacheSealed, fake.cache["pre/v1/1/a/aa/e/0"], "prefix is applied")
}

func TestS3RetriesThenSucceeds(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests,
		http.StatusInternalServerError} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			fake, srv := newFakeS3(t)

			var calls atomic.Int32

			fake.fail = func(*http.Request) int {
				if calls.Add(1) <= 2 {
					return status
				}

				return 0
			}

			st := newTestS3(t, srv, nil)

			_, err := st.Put(context.Background(), "k", []byte("body"), PutOptions{})
			require.NoError(t, err)
			assert.Equal(t, int32(3), calls.Load())

			fake.mu.Lock()
			defer fake.mu.Unlock()

			assert.Equal(t, "body", string(fake.objects["pre/k"]), "the body is resent in full")
		})
	}
}

func TestS3GivesUpAndDoesNotRetryClientErrors(t *testing.T) {
	fake, srv := newFakeS3(t)

	var calls atomic.Int32

	status := http.StatusServiceUnavailable
	fake.fail = func(*http.Request) int {
		calls.Add(1)

		return status
	}

	st := newTestS3(t, srv, func(cfg *S3Config) { cfg.MaxAttempts = 2 })

	_, err := st.Put(context.Background(), "k", []byte("x"), PutOptions{})
	require.Error(t, err)

	var apiErr *S3Error

	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusServiceUnavailable, apiErr.Status)
	assert.Equal(t, "SlowDown", apiErr.Code)
	assert.Equal(t, int32(2), calls.Load())
	assert.NotContains(t, err.Error(), "SK", "errors never carry the secret")

	calls.Store(0)
	status = http.StatusForbidden
	fake.forbidden = "AccessDenied"

	_, err = st.Put(context.Background(), "k", []byte("x"), PutOptions{})
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, int32(1), calls.Load(), "403 is not retried")
}

func TestS3Versioning(t *testing.T) {
	_, srv := newFakeS3(t)
	st := newTestS3(t, srv, nil)

	state, err := st.Versioning(context.Background())
	require.NoError(t, err)
	assert.Equal(t, VersioningOff, state)
	require.NoError(t, CheckWritable(context.Background(), st))

	enabled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w,
			`<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`)
	}))
	defer enabled.Close()

	st = newTestS3(t, enabled, nil)
	require.ErrorContains(t, CheckWritable(context.Background(), st), "versioning is enabled")

	fs, err := NewFS(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, CheckWritable(context.Background(), fs))
}

func TestS3Addressing(t *testing.T) {
	cfg := &S3Config{
		Endpoint: "https://s3.example.net", Region: "r", Bucket: "bkt", Prefix: "run-01/",
		AccessKey: "AK", SecretKey: "SK",
	}

	st, err := NewS3(context.Background(), quietLog(), cfg)
	require.NoError(t, err)
	assert.Equal(t, "https://bkt.s3.example.net/run-01/v1/1/a/aa", st.URL("v1/1/a/aa"))

	cfg.PathStyle = true

	st, err = NewS3(context.Background(), quietLog(), cfg)
	require.NoError(t, err)
	assert.Equal(t, "https://s3.example.net/bkt/run-01/v1/1/a%20b", st.URL("v1/1/a b"))

	cfg.Prefix = "no-slash"
	_, err = NewS3(context.Background(), quietLog(), cfg)
	require.Error(t, err)

	cfg.Prefix = ""
	cfg.Endpoint = "s3.example.net"
	_, err = NewS3(context.Background(), quietLog(), cfg)
	require.Error(t, err)
}

func TestLimiterPaces(t *testing.T) {
	lim := newLimiter(200) // 5 ms apart
	ctx := context.Background()
	start := time.Now()

	var wg sync.WaitGroup

	for range 21 {
		wg.Add(1)

		go func() {
			defer wg.Done()
			assert.NoError(t, lim.Wait(ctx))
		}()
	}

	wg.Wait()

	// 21 slots span 20 intervals = 100 ms.
	assert.GreaterOrEqual(t, time.Since(start), 95*time.Millisecond)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, newLimiter(0.001).Wait(cancelled), context.Canceled)

	var none *limiter

	require.NoError(t, none.Wait(ctx))
	assert.Nil(t, newLimiter(-1))
}

func TestCachedServesFromCacheAndEvicts(t *testing.T) {
	ctx := context.Background()

	backing, err := NewFS(t.TempDir())
	require.NoError(t, err)

	cacheDir := t.TempDir()

	// Only heads are cached here.
	heads := func(key string) bool { return !strings.Contains(key, "/e/") }

	st, err := NewCached(ctx, backing, cacheDir, 1000, heads)
	require.NoError(t, err)

	head := "v1/1/a/00000000000000000000000000000000000000aa"
	chunk := head + "/e/0"

	version, err := st.Put(ctx, head, []byte("head-1"), PutOptions{})
	require.NoError(t, err)

	_, err = st.Put(ctx, chunk, []byte("chunk"), PutOptions{})
	require.NoError(t, err)

	objects, _ := st.Stats()
	assert.Equal(t, 1, objects, "chunks are not cached")

	// Change the backing store behind the cache's back: a cached Get must
	// not notice, an uncached one must.
	_, err = backing.Put(ctx, head, []byte("changed"), PutOptions{})
	require.NoError(t, err)

	_, err = backing.Put(ctx, chunk, []byte("changed"), PutOptions{})
	require.NoError(t, err)

	data, gotVersion, err := st.Get(ctx, head)
	require.NoError(t, err)
	assert.Equal(t, "head-1", string(data))
	assert.Equal(t, version, gotVersion)

	data, _, err = st.Get(ctx, chunk)
	require.NoError(t, err)
	assert.Equal(t, "changed", string(data))

	// A new instance over the same directory picks the entry up.
	again, err := NewCached(ctx, backing, cacheDir, 1000, heads)
	require.NoError(t, err)

	data, gotVersion, err = again.Get(ctx, head)
	require.NoError(t, err)
	assert.Equal(t, "head-1", string(data))
	assert.Equal(t, version, gotVersion)

	// Fill past the limit: the oldest entries go, the store keeps everything.
	for i := range 20 {
		key := fmt.Sprintf("v1/1/a/%040x", i)

		_, err = st.Put(ctx, key, make([]byte, 100), PutOptions{})
		require.NoError(t, err)
	}

	_, used := st.Stats()
	assert.LessOrEqual(t, used, int64(1000))

	data, _, err = st.Get(ctx, head)
	require.NoError(t, err)
	assert.Equal(t, "changed", string(data), "evicted entry is re-read from the store")

	// An object larger than the whole cache is passed through.
	_, err = st.Put(ctx, "v1/1/a/"+strings.Repeat("f", 40), make([]byte, 5000), PutOptions{})
	require.NoError(t, err)

	_, used = st.Stats()
	assert.LessOrEqual(t, used, int64(1000))

	require.NoError(t, st.Delete(ctx, head))

	_, _, err = st.Get(ctx, head)
	require.ErrorIs(t, err, ErrNotFound)
}

// TestCachedReconcile: a cache that was filled against another state of
// the store gives up what it holds of a chain, and only of that chain.
func TestCachedReconcile(t *testing.T) {
	ctx := context.Background()

	backing, err := NewFS(t.TempDir())
	require.NoError(t, err)

	st, err := NewCached(ctx, backing, t.TempDir(), 1<<20, nil)
	require.NoError(t, err)

	const (
		cursor = "v1/1/x/cursor"
		head   = "v1/1/a/aa"
		other  = "v1/10/a/aa"
	)

	for _, key := range []string{head, other, cursor} {
		_, err = st.Put(ctx, key, []byte("first"), PutOptions{})
		require.NoError(t, err)
	}

	read := func(key string) string {
		data, _, getErr := st.Get(ctx, key)
		require.NoError(t, getErr)

		return string(data)
	}

	// The cursor is the one the cache knows: nothing is dropped, whatever
	// the store holds elsewhere.
	_, err = backing.Put(ctx, head, []byte("second"), PutOptions{})
	require.NoError(t, err)
	require.NoError(t, st.Reconcile(ctx, cursor, "v1/1/"))
	assert.Equal(t, "first", read(head))

	// Another writer moved the cursor.
	_, err = backing.Put(ctx, cursor, []byte("second"), PutOptions{})
	require.NoError(t, err)

	_, err = backing.Put(ctx, other, []byte("second"), PutOptions{})
	require.NoError(t, err)

	require.NoError(t, st.Reconcile(ctx, cursor, "v1/1/"))
	assert.Equal(t, "second", read(head))
	assert.Equal(t, "second", read(cursor))
	assert.Equal(t, "first", read(other), "the other chain keeps its copies")

	// The cursor is gone from the store: so is the chain from the cache.
	require.NoError(t, backing.Delete(ctx, cursor))
	require.NoError(t, backing.Delete(ctx, head))
	require.NoError(t, st.Reconcile(ctx, cursor, "v1/1/"))

	_, _, err = st.Get(ctx, head)
	require.ErrorIs(t, err, ErrNotFound)
}

func TestConfigResolvesCredentials(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "s3.env")

	require.NoError(t, os.WriteFile(envFile, []byte(strings.Join([]string{
		"# comment",
		"",
		"S3_ENDPOINT=https://s3.example.net",
		"export S3_REGION='reg'",
		`S3_BUCKET="bkt"`,
		"S3_ACCESS_KEY=env-access",
		"S3_SECRET_KEY=env-secret",
	}, "\n")), 0o600))

	cfg := &Config{Type: TypeS3, EnvFile: envFile, Prefix: "run-01/"}

	got, err := cfg.S3()
	require.NoError(t, err)
	assert.Equal(t, "https://s3.example.net", got.Endpoint)
	assert.Equal(t, "reg", got.Region)
	assert.Equal(t, "bkt", got.Bucket)
	assert.Equal(t, "env-access", got.AccessKey)
	assert.Equal(t, "env-secret", got.SecretKey)
	assert.InDelta(t, DefaultWritesPerSecond, got.WritesPerSecond, 0)
	assert.InDelta(t, DefaultReadsPerSecond, got.ReadsPerSecond, 0)

	// Key files win over the env file, explicit settings over both.
	keyFile := filepath.Join(dir, "secret")
	require.NoError(t, os.WriteFile(keyFile, []byte("file-secret\n"), 0o600))

	cfg.SecretKeyFile = keyFile
	cfg.Bucket = "other"
	cfg.WritesPerSecond = 50

	got, err = cfg.S3()
	require.NoError(t, err)
	assert.Equal(t, "file-secret", got.SecretKey)
	assert.Equal(t, "other", got.Bucket)
	assert.InDelta(t, 50, got.WritesPerSecond, 0)

	// A missing secret is named, a value is never printed.
	t.Setenv(EnvAccessKey, "")
	t.Setenv(EnvSecretKey, "")

	_, err = (&Config{Type: TypeS3, Endpoint: "https://x", Region: "r", Bucket: "b"}).S3()
	require.ErrorContains(t, err, "access key, secret key")

	_, err = (&Config{Type: TypeS3, EnvFile: filepath.Join(dir, "missing")}).S3()
	require.Error(t, err)

	bad := filepath.Join(dir, "bad.env")
	require.NoError(t, os.WriteFile(bad, []byte("S3_SECRET_KEY very-secret-value\n"), 0o600))

	_, err = (&Config{Type: TypeS3, EnvFile: bad}).S3()
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "very-secret-value")
}

func TestOpen(t *testing.T) {
	ctx := context.Background()

	st, err := Open(ctx, quietLog(), &Config{Type: TypeFS, Path: t.TempDir()})
	require.NoError(t, err)
	assert.IsType(t, &FS{}, st)

	_, err = Open(ctx, quietLog(), &Config{Type: "ftp"})
	require.Error(t, err)

	_, err = Open(ctx, quietLog(), &Config{Type: TypeFS})
	require.Error(t, err)
}

// Objects browsers read are written with the public-read ACL, journals
// without any ACL.
func TestS3PublicACL(t *testing.T) {
	fake, srv := newFakeS3(t)
	st := newTestS3(t, srv, nil)
	ctx := context.Background()

	_, err := st.Put(ctx, "v1/1/a/aa", []byte("x"), PutOptions{Public: true})
	require.NoError(t, err)

	_, err = st.Put(ctx, "v1/1/j/0000000001", []byte("x"), PutOptions{})
	require.NoError(t, err)

	fake.mu.Lock()
	defer fake.mu.Unlock()

	assert.Equal(t, "public-read", fake.acl["pre/v1/1/a/aa"])
	assert.Empty(t, fake.acl["pre/v1/1/j/0000000001"])
	assert.True(t, st.Capabilities().PublicACL)
}

// A cache that cannot be written does not fail the store: the object is
// written and read, from the store.
func TestCachedGoesOnWithoutACacheThatCanBeWritten(t *testing.T) {
	ctx := context.Background()

	backing, err := NewFS(t.TempDir())
	require.NoError(t, err)

	cacheDir := t.TempDir()

	st, err := NewCached(ctx, backing, cacheDir, 1<<20, nil)
	require.NoError(t, err)

	_, err = st.Put(ctx, "v1/1/a/one", []byte("first"), PutOptions{})
	require.NoError(t, err)

	// From here on nothing can be created in the cache.
	require.NoError(t, os.Chmod(filepath.Join(cacheDir, "v1"), 0o555))

	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cacheDir, "v1"), 0o755) })

	_, err = st.Put(ctx, "v1/2/a/two", []byte("second"), PutOptions{})
	require.NoError(t, err)

	data, _, err := st.Get(ctx, "v1/2/a/two")
	require.NoError(t, err)
	assert.Equal(t, []byte("second"), data)
	assert.Positive(t, st.WriteFailures())

	objects, _ := st.Stats()
	assert.Equal(t, 1, objects)
}

// A bucket refuses a correctly signed request as wrongly signed now and
// then. That is tried again and counted; it does not fail the write.
func TestS3TriesAgainAfterARefusedSignature(t *testing.T) {
	fake, srv := newFakeS3(t)
	fake.forbidden = "SignatureDoesNotMatch"

	var calls atomic.Int32

	fake.fail = func(*http.Request) int {
		if calls.Add(1) <= 2 {
			return http.StatusForbidden
		}

		return 0
	}

	st := newTestS3(t, srv, nil)

	_, err := st.Put(context.Background(), "v1/1/x/cursor", []byte("{}"), PutOptions{})
	require.NoError(t, err)
	assert.Equal(t, int32(3), calls.Load())

	all, signatures := st.Retries()
	assert.Equal(t, uint64(2), all)
	assert.Equal(t, uint64(2), signatures)
	assert.Same(t, st, S3Of(st))

	// Keys that are wrong end in the same error after the last attempt.
	fake.fail = func(*http.Request) int { return http.StatusForbidden }

	wrong := newTestS3(t, srv, func(cfg *S3Config) { cfg.MaxAttempts = 2 })

	_, err = wrong.Put(context.Background(), "v1/1/x/cursor", []byte("{}"), PutOptions{})

	var refused *S3Error

	require.ErrorAs(t, err, &refused)
	assert.Equal(t, "SignatureDoesNotMatch", refused.Code)
}
