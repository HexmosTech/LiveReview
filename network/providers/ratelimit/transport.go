// Package ratelimit is the HTTP transport every Git provider client uses. It
// keeps calls inside each provider's documented rate limits: it spaces out
// writes, waits for the time a rate-limited response asks for and then
// retries, and gives up early rather than run past the caller's deadline.
//
// Provider documentation it follows (read 2026-12-01):
//   - GitLab.com: 429 with Retry-After and RateLimit-Reset; Free accounts get
//     100 API requests/min and 60 note creations/min.
//   - GitHub: 403 or 429; wait retry-after, else until x-ratelimit-reset when
//     x-ratelimit-remaining is 0, else at least a minute; at least one second
//     between POST/PATCH/PUT/DELETE requests.
//   - Bitbucket Cloud: hourly limits; no documented Retry-After, so back off.
//   - Azure DevOps: 429 with Retry-After; Retry-After can also come on a 200
//     response, meaning "wait before your next request".
//   - Gitea: no built-in limit; a reverse proxy may answer 429.
package ratelimit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type noRetryKey struct{}

// WithoutRetry marks requests made with the returned context so a rate-limited
// response comes straight back instead of being waited out. Repo and PR
// listing uses it: the sync worker reschedules the job itself, which frees the
// worker instead of holding it for the wait.
func WithoutRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRetryKey{}, true)
}

func retriesAllowed(ctx context.Context) bool {
	v, _ := ctx.Value(noRetryKey{}).(bool)
	return !v
}

// Options configures one provider's transport.
type Options struct {
	// Provider names the provider in logs.
	Provider string
	// AttemptTimeout bounds one HTTP attempt, including reading the body. It
	// replaces http.Client.Timeout, which would also count the time spent
	// waiting between retries. Zero means no per-attempt limit.
	AttemptTimeout time.Duration
	// MinWriteInterval is the smallest gap between two POST/PUT/PATCH/DELETE
	// requests sent through this transport.
	MinWriteInterval time.Duration
	// GitHubSemantics treats a 403 carrying rate-limit headers as a rate limit
	// (GitHub sends 403 or 429 for both primary and secondary limits).
	GitHubSemantics bool
	// DefaultWait is used when a rate-limited response says nothing about how
	// long to wait. Zero means exponential backoff (5s, 15s, 45s).
	DefaultWait time.Duration
	// MaxRetries is how many times one request is retried. Zero means 3.
	MaxRetries int
	// MaxWait caps a single wait. Zero means 60s.
	MaxWait time.Duration
}

type paceState struct {
	lastWrite time.Time
	notBefore time.Time
}

// RateLimitDetectedHeader is set on a response the transport classified as rate limited from its body (GitHub's
// secondary limit can be a bare 403 with no rate-limit headers), so callers can tell it from a permission 403
// without reading the body again.
const RateLimitDetectedHeader = "X-Livereview-Rate-Limited"

// credentialKey identifies the credential a request is sent with, without keeping the secret itself.
func credentialKey(req *http.Request) string {
	auth := req.Header.Get("Authorization") + "\x00" + req.Header.Get("PRIVATE-TOKEN")
	if auth == "\x00" {
		return ""
	}
	sum := sha256.Sum256([]byte(auth))
	return hex.EncodeToString(sum[:8])
}

func (t *Transport) stateFor(key string) *paceState {
	if t.pacing == nil {
		t.pacing = map[string]*paceState{}
	}
	st := t.pacing[key]
	if st == nil {
		st = &paceState{}
		t.pacing[key] = st
	}
	return st
}

// Transport is an http.RoundTripper that applies Options around a base transport.
type Transport struct {
	base http.RoundTripper
	opts Options

	// pacing is per credential (a hash of the auth headers), not per client: the webhook reply clients are
	// process-wide singletons shared by every tenant, so one tenant's Retry-After or write spacing must not delay
	// the others.
	mu     sync.Mutex
	pacing map[string]*paceState

	// sleep and now are replaced in tests.
	sleep func(ctx context.Context, d time.Duration) error
	now   func() time.Time
}

// New wraps base (http.DefaultTransport when nil).
func New(base http.RoundTripper, opts Options) *Transport {
	if base == nil {
		base = http.DefaultTransport
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 3
	}
	if opts.MaxWait <= 0 {
		opts.MaxWait = 60 * time.Second
	}
	return &Transport{base: base, opts: opts, sleep: sleepCtx, now: time.Now}
}

// NewClient returns an http.Client whose transport is New(nil, opts). The
// client has no overall Timeout: opts.AttemptTimeout bounds each attempt and
// the request context bounds the whole call, waits included.
func NewClient(opts Options) *http.Client {
	return &http.Client{Transport: New(nil, opts)}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func isWrite(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	for attempt := 0; ; attempt++ {
		if err := t.waitTurn(ctx, req); err != nil {
			return nil, err
		}
		attemptReq := req
		if attempt > 0 {
			if req.Body != nil && req.Body != http.NoBody {
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				attemptReq = req.Clone(ctx)
				attemptReq.Body = body
			}
		}
		resp, err := t.send(attemptReq)
		if err != nil {
			return nil, err
		}
		t.rememberServerDelay(req, resp)

		limited := t.isRateLimited(req, resp)
		if !limited || attempt >= t.opts.MaxRetries || !canResend(req) || !retriesAllowed(ctx) {
			return resp, nil
		}
		wait, ok := t.waitFor(resp, attempt)
		if !ok {
			log.Printf("[WARN] %s rate limited (%d) on %s %s; asked to wait %s, longer than we hold a request, giving up",
				t.opts.Provider, resp.StatusCode, req.Method, req.URL.Path, wait.Round(time.Second))
			return resp, nil
		}
		if deadline, ok := ctx.Deadline(); ok && t.now().Add(wait).After(deadline) {
			// The wait would outlast the caller: hand back the 429 so it can
			// reschedule (sync jobs turn it into a RateLimitedError).
			log.Printf("[WARN] %s rate limited (%d) on %s %s; wait %s exceeds deadline, giving up",
				t.opts.Provider, resp.StatusCode, req.Method, req.URL.Path, wait.Round(time.Second))
			return resp, nil
		}
		log.Printf("[WARN] %s rate limited (%d) on %s %s; retry %d/%d in %s",
			t.opts.Provider, resp.StatusCode, req.Method, req.URL.Path, attempt+1, t.opts.MaxRetries, wait.Round(time.Second))
		drainAndClose(resp.Body)
		if err := t.sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// canResend reports whether a request's body can be sent again.
func canResend(req *http.Request) bool {
	return req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
}

// send runs one attempt with the per-attempt timeout. The timeout's context
// is released when the response body is closed, as http.Client does.
func (t *Transport) send(req *http.Request) (*http.Response, error) {
	if t.opts.AttemptTimeout <= 0 {
		return t.base.RoundTrip(req)
	}
	ctx, cancel := context.WithTimeout(req.Context(), t.opts.AttemptTimeout)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		if errors.Is(err, context.DeadlineExceeded) && req.Context().Err() == nil {
			return nil, &timeoutError{provider: t.opts.Provider, after: t.opts.AttemptTimeout, err: err}
		}
		return nil, err
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type timeoutError struct {
	provider string
	after    time.Duration
	err      error
}

func (e *timeoutError) Error() string {
	return e.provider + " request timed out after " + e.after.String() + ": " + e.err.Error()
}
func (e *timeoutError) Unwrap() error { return e.err }
func (e *timeoutError) Timeout() bool { return true }

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.once.Do(c.cancel)
	return err
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}

// waitTurn blocks until the server-requested delay has passed and, for
// writes, until MinWriteInterval has passed since the previous write.
func (t *Transport) waitTurn(ctx context.Context, req *http.Request) error {
	method := req.Method
	t.mu.Lock()
	st := t.stateFor(credentialKey(req))
	now := t.now()
	ready := st.notBefore
	if isWrite(method) && t.opts.MinWriteInterval > 0 && !st.lastWrite.IsZero() {
		if next := st.lastWrite.Add(t.opts.MinWriteInterval); next.After(ready) {
			ready = next
		}
	}
	if isWrite(method) {
		// Reserve this slot now so concurrent writers queue behind it.
		slot := now
		if ready.After(slot) {
			slot = ready
		}
		st.lastWrite = slot
	}
	t.mu.Unlock()
	if d := ready.Sub(now); d > 0 {
		return t.sleep(ctx, d)
	}
	return ctx.Err()
}

// rememberServerDelay honours a Retry-After that arrives on a successful
// response (Azure DevOps delays clients this way) before the next request.
func (t *Transport) rememberServerDelay(req *http.Request, resp *http.Response) {
	if resp.StatusCode >= 300 {
		return
	}
	d, ok := retryAfter(resp.Header, t.now())
	if !ok || d <= 0 {
		return
	}
	if d > t.opts.MaxWait {
		d = t.opts.MaxWait
	}
	t.mu.Lock()
	st := t.stateFor(credentialKey(req))
	if until := t.now().Add(d); until.After(st.notBefore) {
		st.notBefore = until
	}
	t.mu.Unlock()
}

// isRateLimited reports whether resp means "slow down and try again".
func (t *Transport) isRateLimited(req *http.Request, resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusServiceUnavailable:
		// Only for reads: a 503 on a write may have been processed, and resending could post a comment twice.
		return resp.Header.Get("Retry-After") != "" && !isWrite(req.Method)
	case http.StatusForbidden:
		if !t.opts.GitHubSemantics {
			return false
		}
		if resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return true
		}
		// GitHub's secondary limit can be a bare 403; its message names it.
		if bodyMentionsRateLimit(resp) {
			resp.Header.Set(RateLimitDetectedHeader, "1")
			return true
		}
	}
	return false
}

// bodyMentionsRateLimit peeks at the start of the body for GitHub's rate-limit wording and puts the bytes back.
func bodyMentionsRateLimit(resp *http.Response) bool {
	if resp.Body == nil {
		return false
	}
	head, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	resp.Body = &prefixedBody{Reader: io.MultiReader(bytes.NewReader(head), resp.Body), closer: resp.Body}
	msg := strings.ToLower(string(head))
	return strings.Contains(msg, "secondary rate limit") || strings.Contains(msg, "rate limit exceeded") || strings.Contains(msg, "abuse detection")
}

type prefixedBody struct {
	io.Reader
	closer io.Closer
}

func (b *prefixedBody) Close() error { return b.closer.Close() }

// waitFor picks how long to wait before retrying a rate-limited response. It
// returns false when the wait would exceed MaxWait.
func (t *Transport) waitFor(resp *http.Response, attempt int) (time.Duration, bool) {
	now := t.now()
	d, ok := retryAfter(resp.Header, now)
	if !ok {
		d, ok = resetTime(resp.Header, now, t.opts.GitHubSemantics)
	}
	if !ok {
		if t.opts.DefaultWait > 0 {
			d = t.opts.DefaultWait
		} else {
			d = 5 * time.Second
			for i := 0; i < attempt; i++ {
				d *= 3
			}
		}
	}
	if d > t.opts.MaxWait {
		// The provider wants a longer pause than we will hold a request for
		// (e.g. GitHub's hourly quota is used up). Retrying sooner would just
		// be refused again, and GitHub warns it can ban clients that keep
		// trying, so hand the response back instead.
		return d, false
	}
	// A little jitter so parallel workers don't retry in lockstep.
	d += time.Duration(rand.Int63n(int64(500 * time.Millisecond)))
	return d, true
}

// retryAfter parses Retry-After as seconds or an HTTP date.
func retryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseFloat(v, 64); err == nil {
		if secs < 0 {
			secs = 0
		}
		return time.Duration(secs * float64(time.Second)), true
	}
	if at, err := http.ParseTime(v); err == nil {
		return at.Sub(now), true
	}
	return 0, false
}

// resetTime reads a Unix-time reset header: GitLab's RateLimit-Reset, or
// GitHub's x-ratelimit-reset (only meaningful once the quota is used up).
func resetTime(h http.Header, now time.Time, github bool) (time.Duration, bool) {
	name := "RateLimit-Reset"
	if github {
		if h.Get("X-RateLimit-Remaining") != "0" {
			return 0, false
		}
		name = "X-RateLimit-Reset"
	}
	v := strings.TrimSpace(h.Get(name))
	if v == "" {
		return 0, false
	}
	epoch, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, false
	}
	d := time.Unix(epoch, 0).Sub(now)
	if d < 0 {
		d = 0
	}
	return d, true
}
