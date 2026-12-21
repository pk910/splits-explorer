package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// LiveEnvFile names the environment variable that points the live test at a
// file of S3_* settings. Without it the test is skipped, so unit tests and CI
// never need credentials.
const LiveEnvFile = "SPX_S3_ENV_FILE"

// TestS3Live exercises the client against a real bucket and logs what the
// bucket answers. It writes under its own prefix and removes it afterwards.
//
//	SPX_S3_ENV_FILE=/path/to/s3.env go test ./store -run TestS3Live -v
//
// Set SPX_S3_BURST=1 to also find out what the bucket answers when its rate
// limit is exceeded.
func TestS3Live(t *testing.T) {
	envFile := os.Getenv(LiveEnvFile)
	if envFile == "" {
		t.Skipf("%s is not set", LiveEnvFile)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	prefix := fmt.Sprintf("probe-%d/", time.Now().Unix())

	resolve := func(mutate func(*S3Config)) *S3 {
		cfg, err := (&Config{Type: TypeS3, EnvFile: envFile, Prefix: prefix}).S3()
		require.NoError(t, err)

		cfg.ConditionalWrites = true
		if mutate != nil {
			mutate(cfg)
		}

		st, err := NewS3(ctx, quietLog(), cfg)
		require.NoError(t, err)

		return st
	}

	st := resolve(nil)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cleanCancel()

		removed, err := DeletePrefix(cleanCtx, st, "", 32)
		t.Logf("cleanup: removed %d objects under %s (err=%v)", removed, prefix, err)
	})

	state, err := st.Versioning(ctx)
	require.NoError(t, err)
	t.Logf("versioning: %s", state)
	require.NoError(t, CheckWritable(ctx, st))

	// PUT, HEAD, GET, list.
	const key = "v1/1/a/00000000000000000000000000000000000000aa"

	version, err := st.Put(ctx, key, []byte("head-1"), PutOptions{CacheControl: CacheHead})
	require.NoError(t, err)
	t.Logf("PUT ok, ETag %s", version)

	_, err = st.Put(ctx, key+"/e/000000", []byte("chunk"), PutOptions{CacheControl: CacheImmutable})
	require.NoError(t, err)

	info, err := st.Head(ctx, key)
	require.NoError(t, err)
	t.Logf("HEAD: size %d, Cache-Control %q, Content-Type %q", info.Size, info.CacheControl,
		info.ContentType)
	assert.Equal(t, CacheHead, info.CacheControl)
	assert.Equal(t, version, info.Version)

	info, err = st.Head(ctx, key+"/e/000000")
	require.NoError(t, err)
	assert.Equal(t, CacheImmutable, info.CacheControl)

	data, gotVersion, err := st.Get(ctx, key)
	require.NoError(t, err)
	assert.Equal(t, "head-1", string(data))
	assert.Equal(t, version, gotVersion)

	resp, err := st.do(ctx, s3Request{op: "GET", method: http.MethodGet, key: key}, http.StatusOK)
	require.NoError(t, err)
	t.Logf("GET returns Cache-Control %q", resp.header.Get("Cache-Control"))

	assert.Equal(t, []string{key, key + "/e/000000"}, listKeys(t, st, "v1/1/"))
	t.Log("LIST ok: a head sorts before its chunks")

	// Missing key, signed.
	_, _, err = st.Get(ctx, "v1/1/a/missing")
	t.Logf("signed GET of a missing key: %v", err)
	require.ErrorIs(t, err, ErrNotFound)

	// Anonymous requests: public objects are readable, everything else is not.
	_, err = st.Put(ctx, "v1/public", []byte("public"),
		PutOptions{CacheControl: CacheHead, Public: true})
	require.NoError(t, err)

	for name, target := range map[string]string{
		"public key":  st.URL("v1/public"),
		"private key": st.URL(key),
		"missing key": st.URL("v1/1/a/missing"),
	} {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		require.NoError(t, reqErr)

		anon, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)

		body, _ := io.ReadAll(io.LimitReader(anon.Body, 512))
		_ = anon.Body.Close()

		parsed := parseS3Error(s3Request{}, &s3Response{status: anon.StatusCode, body: body,
			header: anon.Header})

		var apiErr *S3Error

		_ = errors.As(parsed, &apiErr)
		t.Logf("anonymous GET of %s: status %d code %q, protocol %s, Cache-Control %q",
			name, anon.StatusCode, apiErr.Code, anon.Proto, anon.Header.Get("Cache-Control"))
	}

	// Conditional writes.
	_, err = st.Put(ctx, key, []byte("x"), PutOptions{IfVersion: `"00000000000000000000000000000000"`})
	t.Logf("PUT If-Match with a wrong ETag: %v", err)

	conditional := errors.Is(err, ErrVersionMismatch)

	newVersion, err := st.Put(ctx, key, []byte("head-2"), PutOptions{IfVersion: version})
	t.Logf("PUT If-Match with the right ETag: err=%v", err)

	data, _, getErr := st.Get(ctx, key)
	require.NoError(t, getErr)
	t.Logf("object after the conditional writes: %q (conditional writes enforced: %t)",
		string(data), conditional && err == nil && string(data) == "head-2")

	_ = newVersion

	resp, err = st.do(ctx, s3Request{
		op: "PUT", method: http.MethodPut, key: key, body: []byte("y"), write: true,
		headers: map[string]string{"If-None-Match": "*"},
	}, http.StatusOK, http.StatusPreconditionFailed, http.StatusNotImplemented)
	if err != nil {
		t.Logf("PUT If-None-Match:* on an existing key: %v", err)
	} else {
		t.Logf("PUT If-None-Match:* on an existing key: status %d", resp.status)
	}

	// DELETE.
	require.NoError(t, st.Delete(ctx, key))
	require.NoError(t, st.Delete(ctx, key), "deleting a missing key")

	_, _, err = st.Get(ctx, key)
	require.ErrorIs(t, err, ErrNotFound)
	t.Log("DELETE ok, deleting a missing key is not an error")

	if os.Getenv("SPX_S3_BURST") == "" {
		return
	}

	// Rate limits: no pacing, no retries, and look at what comes back.
	burst := resolve(func(cfg *S3Config) {
		cfg.WritesPerSecond = -1
		cfg.ReadsPerSecond = -1
		cfg.MaxAttempts = 1
	})

	_, err = st.Put(ctx, "burst/read", []byte("r"), PutOptions{})
	require.NoError(t, err)

	run := func(name string, total, workers int, op func(i int) error) {
		var (
			mu        sync.Mutex
			results   = make(map[string]int, 4)
			latencies = make([]time.Duration, 0, total)
			finished  = make([]time.Duration, 0, total)
			wg        sync.WaitGroup
		)

		jobs := make(chan int)
		start := time.Now()

		for range workers {
			wg.Add(1)

			go func() {
				defer wg.Done()

				for i := range jobs {
					began := time.Now()
					opErr := op(i)
					label := "ok"

					var apiErr *S3Error

					switch {
					case opErr == nil:
					case errors.As(opErr, &apiErr):
						label = fmt.Sprintf("status %d code %q retry-after %q",
							apiErr.Status, apiErr.Code, apiErr.RetryAfter)
					default:
						label = "transport error"
					}

					mu.Lock()
					results[label]++
					latencies = append(latencies, time.Since(began))
					finished = append(finished, time.Since(start))
					mu.Unlock()
				}
			}()
		}

		for i := range total {
			jobs <- i
		}

		close(jobs)
		wg.Wait()

		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		sort.Slice(finished, func(i, j int) bool { return finished[i] < finished[j] })

		at := func(list []time.Duration, q float64) time.Duration {
			return list[min(len(list)-1, int(q*float64(len(list))))].Round(time.Millisecond)
		}

		done99 := at(finished, 0.99)
		labels := make([]string, 0, len(results))

		for label := range results {
			labels = append(labels, label)
		}

		sort.Strings(labels)
		t.Logf("%s burst: %d requests, %d workers; 99%% done after %s = %.0f/s; all after %s",
			name, total, workers, done99, 0.99*float64(total)/done99.Seconds(),
			at(finished, 1))
		t.Logf("    latency p50 %s  p90 %s  p99 %s  max %s", at(latencies, 0.5),
			at(latencies, 0.9), at(latencies, 0.99), at(latencies, 1))

		for _, label := range labels {
			t.Logf("    %6d  %s", results[label], label)
		}
	}

	run("PUT", 4000, 256, func(i int) error {
		_, putErr := burst.Put(ctx, fmt.Sprintf("burst/w/%05d", i), []byte("w"), PutOptions{})

		return putErr
	})

	run("GET", 8000, 384, func(int) error {
		_, _, getErr := burst.Get(ctx, "burst/read")

		return getErr
	})
}
