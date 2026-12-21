package store

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The examples of "Signature Calculations for the Authorization Header" in
// the Amazon S3 API reference: published keys, requests and signatures.
func TestSigV4AgainstPublishedExamples(t *testing.T) {
	const (
		accessKey = "AKIAIOSFODNN7EXAMPLE"
		secretKey = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
		region    = "us-east-1"
		host      = "examplebucket.s3.amazonaws.com"
	)

	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		method      string
		path        string
		rawPath     string
		query       string
		headers     map[string]string
		payloadHash string
		signed      string
		signature   string
	}{
		{
			name:        "GET object with a range",
			method:      http.MethodGet,
			path:        "/test.txt",
			headers:     map[string]string{"Range": "bytes=0-9"},
			payloadHash: emptyPayloadHash,
			signed:      "host;range;x-amz-content-sha256;x-amz-date",
			signature:   "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
		},
		{
			name:    "PUT object",
			method:  http.MethodPut,
			path:    "/test$file.text",
			rawPath: "/test%24file.text",
			headers: map[string]string{
				"Date":                "Fri, 24 May 2013 00:00:00 GMT",
				"X-Amz-Storage-Class": "REDUCED_REDUNDANCY",
			},
			payloadHash: "44ce7dd67c959e0d3524ffac1771dfbba87d2b6b4b4e99e42034a8b803f8b072",
			signed:      "date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class",
			signature:   "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
		},
		{
			name:        "GET bucket lifecycle",
			method:      http.MethodGet,
			path:        "/",
			query:       "lifecycle",
			payloadHash: emptyPayloadHash,
			signed:      "host;x-amz-content-sha256;x-amz-date",
			signature:   "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543",
		},
		{
			name:        "list objects",
			method:      http.MethodGet,
			path:        "/",
			query:       "max-keys=2&prefix=J",
			payloadHash: emptyPayloadHash,
			signed:      "host;x-amz-content-sha256;x-amz-date",
			signature:   "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, "https://"+host+tt.path, nil)
			require.NoError(t, err)

			req.URL.Path = tt.path
			req.URL.RawPath = tt.rawPath
			req.URL.RawQuery = tt.query

			for name, value := range tt.headers {
				req.Header.Set(name, value)
			}

			signV4(req, accessKey, secretKey, region, tt.payloadHash, now)

			auth := req.Header.Get("Authorization")
			assert.Equal(t, "20130524T000000Z", req.Header.Get("X-Amz-Date"))
			assert.Contains(t, auth,
				"Credential="+accessKey+"/20130524/us-east-1/s3/aws4_request")
			assert.Contains(t, auth, "SignedHeaders="+tt.signed+",")
			assert.True(t, strings.HasSuffix(auth, "Signature="+tt.signature), auth)
		})
	}
}

func TestURIEncode(t *testing.T) {
	assert.Equal(t, "AZaz09-_.~", uriEncode("AZaz09-_.~", false))
	assert.Equal(t, "a%2Fb%20c%24%2B%3D", uriEncode("a/b c$+=", false))
	assert.Equal(t, "/a/b%20c", uriEncode("/a/b c", true))
	assert.Equal(t, "%C3%A9", uriEncode("é", false))
	assert.Equal(t, "a=&b=1", canonicalQuery("b=1&a"))
	assert.Empty(t, canonicalQuery(""))
}
