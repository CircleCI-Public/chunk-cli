package httpcl_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	hc "github.com/CircleCI-Public/chunk-cli/internal/httpcl"
)

func TestCallJSONRoundTrip(t *testing.T) {
	type reqBody struct {
		Name string `json:"name"`
	}
	type respBody struct {
		Greeting string `json:"greeting"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Check(t, cmp.Equal(r.Header.Get("Content-Type"), "application/json; charset=utf-8"))
		assert.Check(t, cmp.Equal(r.Header.Get("Authorization"), "Bearer test-token"))

		// Check rather than a fatal assertion throughout this handler: it runs on
		// the server's goroutine, where FailNow is not allowed.
		var body reqBody
		assert.Check(t, cmp.Nil(json.NewDecoder(r.Body).Decode(&body)))

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(respBody{Greeting: "hello " + body.Name})
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:   srv.URL,
		AuthToken: "test-token",
	})

	var resp respBody
	status, err := c.Call(context.Background(), hc.NewRequest("POST", "/test",
		hc.Body(reqBody{Name: "world"}),
		hc.JSONDecoder(&resp),
	))
	assert.NilError(t, err)
	assert.Equal(t, status, 200)
	assert.Equal(t, resp.Greeting, "hello world")
}

func TestCallHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}`))
	}))
	defer srv.Close()

	c := hc.New(hc.Config{BaseURL: srv.URL})

	status, err := c.Call(context.Background(), hc.NewRequest("GET", "/missing"))
	assert.Equal(t, status, 404)
	assert.Assert(t, hc.HasStatusCode(err, http.StatusNotFound), "want an HTTPError with 404, got %v", err)
}

func TestDisableRetries(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:        srv.URL,
		DisableRetries: true,
	})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.Assert(t, err != nil, "expected an error for the 503")
	assert.Equal(t, attempts.Load(), int32(1), "retries are disabled")
}

func TestCallCustomAuthHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Check(t, cmp.Equal(r.Header.Get("x-api-key"), "my-key"))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:    srv.URL,
		AuthToken:  "my-key",
		AuthHeader: "x-api-key",
	})

	status, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.NilError(t, err)
	assert.Equal(t, status, 200)
}

func TestCallBearerPrefix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/x" {
			assert.Check(t, cmp.Equal(r.Header.Get("Authorization"), "Bearer tok"))
			assert.Check(t, cmp.Equal(r.Header.Get("Circle-Token"), ""))
		} else {
			assert.Check(t, cmp.Equal(r.Header.Get("Authorization"), ""))
			assert.Check(t, cmp.Equal(r.Header.Get("Circle-Token"), "tok"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:      srv.URL,
		AuthToken:    "tok",
		AuthHeader:   "Circle-Token",
		BearerPrefix: "/api/v3/",
	})

	for _, route := range []string{"/api/v3/x", "/api/v2/me"} {
		_, err := c.Call(context.Background(), hc.NewRequest("GET", route))
		assert.NilError(t, err)
	}
}

func TestHeaderOverridesDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Client defaults to "application/json"; a per-request Header must
		// replace it, not append, or Header.Get on the server still sees JSON.
		assert.Check(t, cmp.DeepEqual(r.Header.Values("Accept"), []string{"text/event-stream"}))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{BaseURL: srv.URL})

	status, err := c.Call(context.Background(), hc.NewRequest("GET", "/",
		hc.Header("Accept", "text/event-stream"),
	))
	assert.NilError(t, err)
	assert.Equal(t, status, 200)
}

func TestRouteParams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Check(t, cmp.Equal(r.URL.Path, "/api/v2/sidecar/instances/sb-42/exec"))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{BaseURL: srv.URL, DisableRetries: true})

	status, err := c.Call(context.Background(), hc.NewRequest("GET",
		"/api/v2/sidecar/instances/%s/exec",
		hc.RouteParams("sb-42"),
	))
	assert.NilError(t, err)
	assert.Equal(t, status, 200)
}

func TestRetryOn429_RetriesWithinBudget(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:          srv.URL,
		RetryOn429Budget: 10 * time.Second,
	})

	status, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.NilError(t, err, "the retry must recover the call")
	assert.Equal(t, status, 200)
	assert.Equal(t, attempts.Load(), int32(2))
}

func TestRetryOn429_BailsWhenRetryAfterExceedsBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:          srv.URL,
		RetryOn429Budget: 30 * time.Second,
	})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.Assert(t, err != nil)
	assert.Assert(t, hc.IsRateLimitError(err), "want a RateLimitError, got %v", err)
}

func TestRetryOn429_MessageContainsBackoffHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "45")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:          srv.URL,
		RetryOn429Budget: 30 * time.Second,
	})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.Assert(t, err != nil)
	msg := err.Error()
	assert.Check(t, cmp.Contains(msg, "rate limited"))
	assert.Check(t, cmp.Contains(msg, "try again later"))
}

func TestRetryOn429_DisabledByDefault(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	// No RetryOn429Budget — falls through to DefaultRetryPolicy which
	// retries 429 up to RetryMax times with normal backoff (not a budget error).
	c := hc.New(hc.Config{
		BaseURL:        srv.URL,
		DisableRetries: true,
	})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.Assert(t, err != nil, "expected an error for the 429")
	assert.Assert(t, !hc.IsRateLimitError(err), "no budget configured, so this must stay a plain HTTPError")
	assert.Equal(t, attempts.Load(), int32(1), "retries are disabled")
}

func TestRetryOn429_NoTimeout5xxStillCapsAtThreeWithBudgetSet(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:          srv.URL,
		RetryOn429Budget: 30 * time.Second,
	})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/", hc.NoTimeout()))
	assert.Assert(t, err != nil, "expected an error for the 500")
	assert.Assert(t, !hc.IsRateLimitError(err), "a 500 must stay a plain HTTPError")
	assert.Equal(t, attempts.Load(), int32(4), "1 attempt + 3 retries")
}

func TestDeprecationWarning_SunsetHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", "Sat, 01 Jan 2028 00:00:00 GMT")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var msgs []string
	c := hc.New(hc.Config{BaseURL: srv.URL, OnWarn: func(msg string) { msgs = append(msgs, msg) }})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.NilError(t, err)
	assert.Assert(t, len(msgs) > 0, "expected a deprecation warning, got none")
	assert.Check(t, cmp.Contains(msgs[0], "deprecated"))
	assert.Check(t, cmp.Contains(msgs[0], "days"), "the warning must say how long is left")
}

func TestDeprecationWarning_DeprecationOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var msgs []string
	c := hc.New(hc.Config{BaseURL: srv.URL, OnWarn: func(msg string) { msgs = append(msgs, msg) }})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.NilError(t, err)
	assert.Assert(t, len(msgs) > 0, "expected a deprecation warning, got none")
	assert.Check(t, cmp.Contains(msgs[0], "deprecated"))
}

func TestDeprecationWarning_NoCallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Sunset", "Sat, 01 Jan 2027 00:00:00 GMT")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// no OnWarn — must not panic
	c := hc.New(hc.Config{BaseURL: srv.URL})
	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.NilError(t, err)
}

func TestDeprecationWarning_NoHeadersNoCallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	called := false
	c := hc.New(hc.Config{BaseURL: srv.URL, OnWarn: func(msg string) { called = true }})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.NilError(t, err)
	assert.Check(t, !called, "OnWarn must not fire without deprecation headers")
}

func TestRouteParamsMultiple(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Check(t, cmp.Equal(r.URL.Path, "/api/v2/agents/org/org-1/project/proj-2/runs"))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{BaseURL: srv.URL, DisableRetries: true})

	status, err := c.Call(context.Background(), hc.NewRequest("POST",
		"/api/v2/agents/org/%s/project/%s/runs",
		hc.RouteParams("org-1", "proj-2"),
	))
	assert.NilError(t, err)
	assert.Equal(t, status, 200)
}

// TestRetries504ThenSucceeds pins that a Gateway Timeout is retried and recovered
// from without the caller seeing it.
//
// The sidecar API answers 504 when a sidecar agent does not reply inside the API's
// own per-call budget. That is a transient stall — measured in production, one
// sidecar produced four in a single minute while serving eighteen commands either
// side of them — so a client that surfaced it as a failure would turn a momentary
// hiccup into a failed command. Previously the API reported these as 500, which
// this policy also retries; the point of the test is that the more accurate status
// did not quietly opt out of retrying.
func TestRetries504ThenSucceeds(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := hc.New(hc.Config{BaseURL: srv.URL, RetryOn429Budget: 30 * time.Second})

	var body struct {
		OK bool `json:"ok"`
	}
	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/", hc.JSONDecoder(&body)))
	assert.NilError(t, err, "a retried 504 must not reach the caller")
	assert.Assert(t, body.OK, "the second attempt's body must be decoded")
	assert.Equal(t, attempts.Load(), int32(2), "1 attempt + 1 retry")
}

// TestRetries504Exhausted pins the attempt count when every attempt times out, so
// a 504 costs the same bounded number of tries as any other 5xx rather than
// hanging or retrying forever.
func TestRetries504Exhausted(t *testing.T) {
	var attempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{BaseURL: srv.URL, RetryOn429Budget: 30 * time.Second})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/"))
	assert.Assert(t, err != nil, "expected an error once the retries are spent")
	assert.Equal(t, attempts.Load(), int32(4), "1 attempt + 3 retries")
}

// A 401 is the only signal that a long-lived client's token has gone stale.
// Reloading and retrying is what lets a process that outlives a login — the
// chunk daemon holds one client for its whole life — pick the new token up.
func TestReloadToken_RetriesOnceWithTheNewToken(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("Circle-Token")
		seen = append(seen, tok)
		if tok != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	var reloads atomic.Int32
	cl := hc.New(hc.Config{
		BaseURL:    srv.URL,
		AuthToken:  "stale",
		AuthHeader: "Circle-Token",
		ReloadToken: func() (string, error) {
			reloads.Add(1)
			return "fresh", nil
		},
	})

	status, err := cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(status, http.StatusOK))
	assert.Check(t, cmp.DeepEqual(seen, []string{"stale", "fresh"}),
		"the retry must carry the reloaded token")
	assert.Check(t, cmp.Equal(reloads.Load(), int32(1)))
}

// Retrying with the same token would only buy a second 401, and looping on
// reload would turn a revoked token into a keychain read per request.
func TestReloadToken_NoRetryWhenTokenIsUnchanged(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	cl := hc.New(hc.Config{
		BaseURL:     srv.URL,
		AuthToken:   "stale",
		AuthHeader:  "Circle-Token",
		ReloadToken: func() (string, error) { return "stale", nil },
	})

	status, err := cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
	assert.Check(t, cmp.Equal(status, http.StatusUnauthorized))
	assert.Check(t, err != nil, "expected the 401 to surface as an error")
	assert.Check(t, cmp.Equal(calls.Load(), int32(1)), "an unchanged token must not be retried")
}

// A failed reload must not mask the 401, which is the more useful of the two.
func TestReloadToken_ReloadFailureSurfacesTheOriginal401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	cl := hc.New(hc.Config{
		BaseURL:     srv.URL,
		AuthToken:   "stale",
		AuthHeader:  "Circle-Token",
		ReloadToken: func() (string, error) { return "", errors.New("keychain unavailable") },
	})

	status, err := cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
	assert.Check(t, cmp.Equal(status, http.StatusUnauthorized))
	assert.Check(t, hc.HasStatusCode(err, http.StatusUnauthorized),
		"want the original 401, got %v", err)
}

// Without a ReloadToken the client behaves exactly as before.
func TestReloadToken_AbsentMeansNoRetry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	cl := hc.New(hc.Config{BaseURL: srv.URL, AuthToken: "stale", AuthHeader: "Circle-Token"})
	_, _ = cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
	assert.Check(t, cmp.Equal(calls.Load(), int32(1)))
}

// The first attempt drains the request body, so the retry has to send its own
// copy — otherwise a reloaded token would resend an empty POST.
func TestReloadToken_RetryResendsTheBody(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, strings.TrimSpace(string(b)))
		if r.Header.Get("Circle-Token") != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	cl := hc.New(hc.Config{
		BaseURL:     srv.URL,
		AuthToken:   "stale",
		AuthHeader:  "Circle-Token",
		ReloadToken: func() (string, error) { return "fresh", nil },
	})

	_, err := cl.Call(context.Background(),
		hc.NewRequest(http.MethodPost, "/x", hc.Body(map[string]string{"name": "chunk"})))
	assert.NilError(t, err)
	assert.Assert(t, cmp.Len(bodies, 2))
	assert.Check(t, cmp.Equal(bodies[1], bodies[0]), "the retry must resend the original body")
}

// Concurrent 401s must not each trigger a read: on a daemon streaming several
// commands this is a keychain round trip per goroutine.
func TestReloadToken_Concurrent401sReloadOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Circle-Token") != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	var reloads atomic.Int32
	cl := hc.New(hc.Config{
		BaseURL:    srv.URL,
		AuthToken:  "stale",
		AuthHeader: "Circle-Token",
		ReloadToken: func() (string, error) {
			reloads.Add(1)
			return "fresh", nil
		},
	})

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
		}()
	}
	wg.Wait()

	assert.Check(t, cmp.Equal(reloads.Load(), int32(1)),
		"concurrent 401s must collapse into a single read")
}

// The reload must not be performed under the token lock. Holding it there would
// stall every other in-flight request on a keychain read — the same
// mutex-around-slow-IO problem that moving credential resolution out of the
// daemon was meant to remove.
//
// The discriminating signal is whether a second request reaches the server at
// all while a reload is parked. It cannot, if reading the token requires a lock
// the reload is holding.
func TestReloadToken_DoesNotBlockReadersDuringReload(t *testing.T) {
	var hits atomic.Int32
	reachedServer := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) > 1 {
			reachedServer <- struct{}{}
		}
		if r.Header.Get("Circle-Token") != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	reloading := make(chan struct{})
	release := make(chan struct{})
	cl := hc.New(hc.Config{
		BaseURL:    srv.URL,
		AuthToken:  "stale",
		AuthHeader: "Circle-Token",
		ReloadToken: func() (string, error) {
			close(reloading)
			<-release // stand in for a slow keychain read
			return "fresh", nil
		},
	})

	first := make(chan struct{})
	go func() {
		defer close(first)
		_, _ = cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
	}()

	<-reloading // a reload is now in flight and parked

	second := make(chan struct{})
	go func() {
		defer close(second)
		_, _ = cl.Call(context.Background(), hc.NewRequest(http.MethodGet, "/x"))
	}()

	select {
	case <-reachedServer:
		// Read the token and made its request while the reload was parked.
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("second request never reached the server: readers are blocked on the reload")
	}

	close(release)
	<-first
	<-second
}

func TestRequestTimeoutOverridesClientTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	c := hc.New(hc.Config{BaseURL: srv.URL, Timeout: time.Hour})

	start := time.Now()
	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/", hc.Timeout(50*time.Millisecond)))
	assert.Assert(t, errors.Is(err, context.DeadlineExceeded), "got %v", err)
	assert.Assert(t, time.Since(start) < 10*time.Second, "request timeout must replace the client timeout")
}

// TestRequestTimeoutSurvivesRetryBudget pins that a 429 retry budget extends
// a per-request timeout rather than replacing it with the client default.
func TestRequestTimeoutSurvivesRetryBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := hc.New(hc.Config{
		BaseURL:          srv.URL,
		Timeout:          50 * time.Millisecond,
		RetryOn429Budget: 50 * time.Millisecond,
	})

	_, err := c.Call(context.Background(), hc.NewRequest("GET", "/", hc.Timeout(5*time.Second)))
	assert.NilError(t, err)
}
