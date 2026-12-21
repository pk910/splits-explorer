package store

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	sigAlgorithm     = "AWS4-HMAC-SHA256"
	sigService       = "s3"
	sigTimeFormat    = "20060102T150405Z"
	emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// signV4 signs req with AWS Signature Version 4 for S3 and sets the
// Authorization, x-amz-date and x-amz-content-sha256 headers. Every header
// present on the request is signed, plus the host. The request URL must
// already carry the exact path encoding (RawPath) and a query string encoded
// with uriEncode.
func signV4(req *http.Request, accessKey, secretKey, region, payloadHash string, now time.Time) {
	now = now.UTC()
	amzDate := now.Format(sigTimeFormat)
	day := amzDate[:8]

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}

	names := make([]string, 0, len(req.Header)+1)
	values := make(map[string]string, len(req.Header)+1)

	names = append(names, "host")
	values["host"] = host

	for name, list := range req.Header {
		lower := strings.ToLower(name)
		if lower == "authorization" {
			continue
		}

		trimmed := make([]string, 0, len(list))
		for _, value := range list {
			trimmed = append(trimmed, strings.Join(strings.Fields(value), " "))
		}

		names = append(names, lower)
		values[lower] = strings.Join(trimmed, ",")
	}

	sort.Strings(names)

	var canonical strings.Builder

	canonical.WriteString(req.Method)
	canonical.WriteByte('\n')
	canonical.WriteString(req.URL.EscapedPath())
	canonical.WriteByte('\n')
	canonical.WriteString(canonicalQuery(req.URL.RawQuery))
	canonical.WriteByte('\n')

	for _, name := range names {
		canonical.WriteString(name)
		canonical.WriteByte(':')
		canonical.WriteString(values[name])
		canonical.WriteByte('\n')
	}

	signedHeaders := strings.Join(names, ";")

	canonical.WriteByte('\n')
	canonical.WriteString(signedHeaders)
	canonical.WriteByte('\n')
	canonical.WriteString(payloadHash)

	scope := day + "/" + region + "/" + sigService + "/aws4_request"
	requestHash := sha256.Sum256([]byte(canonical.String()))
	stringToSign := sigAlgorithm + "\n" + amzDate + "\n" + scope + "\n" +
		hex.EncodeToString(requestHash[:])

	key := hmacSHA256([]byte("AWS4"+secretKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, sigService)
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, stringToSign))

	req.Header.Set("Authorization", sigAlgorithm+
		" Credential="+accessKey+"/"+scope+
		",SignedHeaders="+signedHeaders+
		",Signature="+signature)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))

	return mac.Sum(nil)
}

// canonicalQuery sorts the parameters of an already encoded query string.
// A parameter without "=" gets an empty value, as SigV4 requires.
func canonicalQuery(raw string) string {
	if raw == "" {
		return ""
	}

	parts := strings.Split(raw, "&")
	for i, part := range parts {
		if !strings.Contains(part, "=") {
			parts[i] = part + "="
		}
	}

	sort.Strings(parts)

	return strings.Join(parts, "&")
}

// uriEncode percent-encodes s the way SigV4 wants: everything except
// A-Z a-z 0-9 - _ . ~ is encoded, with upper-case hex digits. A slash is kept
// only if keepSlash is set (object key paths).
func uriEncode(s string, keepSlash bool) string {
	const upperHex = "0123456789ABCDEF"

	var out strings.Builder

	out.Grow(len(s) + 8)

	for i := 0; i < len(s); i++ {
		c := s[i]

		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.', c == '~':
			out.WriteByte(c)
		case c == '/' && keepSlash:
			out.WriteByte(c)
		default:
			out.WriteByte('%')
			out.WriteByte(upperHex[c>>4])
			out.WriteByte(upperHex[c&0x0f])
		}
	}

	return out.String()
}
