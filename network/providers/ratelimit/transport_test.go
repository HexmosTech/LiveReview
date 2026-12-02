package ratelimit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock makes waits instant and records them.
type fakeClock struct {
	now   time.Time
	waits []time.Duration
}

func (c *fakeClock) install(t *Transport) {
	t.now = func() time.Time { return c.now }
	t.sleep = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.waits = append(c.waits, d)
		c.now = c.now.Add(d)
		return nil
	}
}

func newTestClient(opts Options) (*http.Client, *fakeClock) {
	tr := New(nil, opts)
	clock := &fakeClock{now: time.Unix(1_800_000_000, 0)}
	clock.install(tr)
	return &http.Client{Transport: tr}, clock
}

func TestRetriesAfterRetryAfter(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "gitlab"})
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || calls != 2 {
		t.Fatalf("status %d after %d calls, want 200 after 2", resp.StatusCode, calls)
	}
	if len(clock.waits) != 1 || clock.waits[0] < 7*time.Second || clock.waits[0] > 8*time.Second {
		t.Fatalf("waits %v, want one ~7s wait", clock.waits)
	}
}

func TestPostBodyIsResent(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if len(bodies) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client, _ := newTestClient(Options{Provider: "gitlab"})
	resp, err := client.Post(srv.URL, "application/json", strings.NewReader(`{"body":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || len(bodies) != 2 || bodies[1] != `{"body":"hi"}` {
		t.Fatalf("status %d bodies %q", resp.StatusCode, bodies)
	}
}

func TestGivesUpAfterMaxRetries(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "bitbucket"})
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || calls != 4 {
		t.Fatalf("status %d after %d calls, want 429 after 4", resp.StatusCode, calls)
	}
	// No Retry-After: exponential backoff 5s, 15s, 45s (+ jitter).
	want := []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}
	for i, w := range want {
		if clock.waits[i] < w || clock.waits[i] > w+time.Second {
			t.Fatalf("wait %d = %s, want ~%s", i, clock.waits[i], w)
		}
	}
}

func TestPlain403IsNotRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("X-RateLimit-Remaining", "4000")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	client, _ := newTestClient(Options{Provider: "github", GitHubSemantics: true, DefaultWait: time.Minute})
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || calls != 1 {
		t.Fatalf("status %d after %d calls, want 403 after 1", resp.StatusCode, calls)
	}
}

func TestGitHubSecondaryLimit403IsRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "github", GitHubSemantics: true, DefaultWait: time.Minute})
	resp, err := client.Post(srv.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || clock.waits[0] < 30*time.Second {
		t.Fatalf("status %d waits %v", resp.StatusCode, clock.waits)
	}
}

func TestGitHubPrimaryLimitUsesResetAndGivesUpWhenTooLong(t *testing.T) {
	var calls int32
	var reset int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "github", GitHubSemantics: true, DefaultWait: time.Minute})
	reset = clock.now.Add(20 * time.Minute).Unix() // quota resets in 20 minutes
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || calls != 1 || len(clock.waits) != 0 {
		t.Fatalf("status %d calls %d waits %v: want an immediate give-up", resp.StatusCode, calls, clock.waits)
	}
}

func TestDoesNotWaitPastDeadline(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "50")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "gitlab"})
	ctx, cancel := context.WithDeadline(context.Background(), clock.now.Add(10*time.Second))
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || calls != 1 || len(clock.waits) != 0 {
		t.Fatalf("status %d calls %d waits %v", resp.StatusCode, calls, clock.waits)
	}
}

func TestWritesArePaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "github", MinWriteInterval: time.Second})
	for i := 0; i < 3; i++ {
		resp, err := client.Post(srv.URL, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	// GETs are not paced.
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(clock.waits) != 2 || clock.waits[0] != time.Second || clock.waits[1] != time.Second {
		t.Fatalf("waits %v, want two 1s gaps between three writes", clock.waits)
	}
}

func TestRetryAfterOnSuccessDelaysNextRequest(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "3")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "azuredevops"})
	for i := 0; i < 2; i++ {
		resp, err := client.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if len(clock.waits) != 1 || clock.waits[0] != 3*time.Second {
		t.Fatalf("waits %v, want one 3s delay before the second request", clock.waits)
	}
}

func TestAttemptTimeoutDoesNotCutBodyRead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	client := NewClient(Options{Provider: "gitea", AttemptTimeout: 5 * time.Second})
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || string(b) != "hello" {
		t.Fatalf("body %q err %v", b, err)
	}
}

func TestAttemptTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()

	client := NewClient(Options{Provider: "gitea", AttemptTimeout: 50 * time.Millisecond})
	_, err := client.Get(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err %v, want a timeout", err)
	}
}

func TestWithoutRetryReturnsRateLimitAtOnce(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "bitbucket"})
	req, _ := http.NewRequestWithContext(WithoutRetry(context.Background()), http.MethodGet, srv.URL, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || calls != 1 || len(clock.waits) != 0 {
		t.Fatalf("status %d calls %d waits %v", resp.StatusCode, calls, clock.waits)
	}
}

func TestGitHubBare403SecondaryLimitIsRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "github", GitHubSemantics: true, DefaultWait: time.Minute})
	resp, err := client.Post(srv.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || calls != 2 || clock.waits[0] < time.Minute {
		t.Fatalf("status %d calls %d waits %v, want a retry after the default minute", resp.StatusCode, calls, clock.waits)
	}
}

func TestBare403BodyIsKeptAndMarked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"message":"You have exceeded a secondary rate limit."}`)
	}))
	defer srv.Close()

	// No retries left to spend: the caller gets the 403 back with its body intact and the marker header.
	client, _ := newTestClient(Options{Provider: "github", GitHubSemantics: true, DefaultWait: time.Minute, MaxRetries: 1})
	req, _ := http.NewRequestWithContext(WithoutRetry(context.Background()), http.MethodGet, srv.URL, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.Header.Get(RateLimitDetectedHeader) != "1" || !strings.Contains(string(b), "secondary rate limit") {
		t.Fatalf("header %q body %q", resp.Header.Get(RateLimitDetectedHeader), b)
	}
}

func TestPacingIsPerCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	client, clock := newTestClient(Options{Provider: "github", MinWriteInterval: time.Second})
	post := func(token string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader("{}"))
		req.Header.Set("Authorization", "token "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	post("tenant-a")
	post("tenant-b") // another tenant on the same shared client: no wait
	post("tenant-a") // same tenant again: waits its 1s
	if len(clock.waits) != 1 || clock.waits[0] != time.Second {
		t.Fatalf("waits %v, want a single 1s wait for tenant-a's second write", clock.waits)
	}
}

func TestServiceUnavailableWriteIsNotRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	client, _ := newTestClient(Options{Provider: "gitlab"})
	resp, err := client.Post(srv.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls != 1 {
		t.Fatalf("calls %d: a 503 on a write may have been processed and must not be resent", calls)
	}
}
