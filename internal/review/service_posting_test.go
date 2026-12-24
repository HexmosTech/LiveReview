package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/livereview/internal/providers"
	"github.com/livereview/pkg/models"
)

func TestIsPostingPermissionError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"github 403", fmt.Errorf("failed to post summary comment: GitHub general comment failed: 403 Forbidden"), true},
		{"github app token on a repo it is not installed on", errors.New("Resource not accessible by integration"), true},
		{"server error", errors.New("GitHub general comment failed: 502 Bad Gateway"), false},
		{"network", errors.New("dial tcp: i/o timeout"), false},
		{"not found", errors.New("GitHub general comment failed: 404 Not Found"), false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPostingPermissionError(tc.err); got != tc.want {
				t.Errorf("isPostingPermissionError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsPostingPermissionErrorIgnoresRateLimits(t *testing.T) {
	err := errors.New("GitHub line comment failed: GitHub rate limit exceeded (status 403)")
	if isPostingPermissionError(err) {
		t.Fatal("a GitHub rate-limit 403 is not a permission problem")
	}
}

// fakePoster records posts and fails the ones listed in failAt (by inline-comment index) or the summary.
type fakePoster struct {
	providers.Provider
	summaryErr error
	failAt     map[int]error
	posted     int
}

func (f *fakePoster) PostComment(ctx context.Context, mrID string, c *models.ReviewComment) error {
	return f.summaryErr
}

func (f *fakePoster) PostComments(ctx context.Context, mrID string, comments []*models.ReviewComment) error {
	i := -1
	return providers.PostEach(ctx, comments, func(c *models.ReviewComment) error {
		i++
		if err := f.failAt[i]; err != nil {
			return err
		}
		f.posted++
		return nil
	})
}

func reviewWith(n int) *models.ReviewResult {
	r := &models.ReviewResult{Summary: "summary"}
	for i := 0; i < n; i++ {
		r.Comments = append(r.Comments, &models.ReviewComment{FilePath: "a.go", Line: i + 1, Content: "finding"})
	}
	return r
}

func TestPostReviewResultsKeepsGoingAndReports(t *testing.T) {
	rateLimited := errors.New("API request failed with status 429: Rate limit exceeded")
	s := &Service{}

	// Everything posted.
	if perr := s.postReviewResults(context.Background(), &fakePoster{}, "1", reviewWith(3), nil, "1", "", false); perr != nil {
		t.Fatalf("all posted: %v", perr)
	}

	// Comments 22-25 rate limited (Lince's review): the other 21 still post, kind partial.
	p := &fakePoster{failAt: map[int]error{21: rateLimited, 22: rateLimited, 23: rateLimited, 24: rateLimited}}
	perr := s.postReviewResults(context.Background(), p, "1", reviewWith(25), nil, "1", "", false)
	if perr == nil || p.posted != 21 || perr.Posted != 21 || perr.Total != 25 || perr.Kind() != "partial" {
		t.Fatalf("partial: posted=%d perr=%+v", p.posted, perr)
	}
	if PostingReason(perr.First) != "the Git provider's rate limit" {
		t.Fatalf("reason %q", PostingReason(perr.First))
	}

	// Summary refused by a rate limit: the inline comments are skipped (they would hit the same limit).
	p = &fakePoster{summaryErr: rateLimited}
	perr = s.postReviewResults(context.Background(), p, "1", reviewWith(2), nil, "1", "", false)
	if perr == nil || p.posted != 0 || perr.Kind() != "failed" || PostingReason(perr.First) != "the Git provider's rate limit" {
		t.Fatalf("summary rate limited: posted=%d perr=%+v", p.posted, perr)
	}

	// Summary refused for another reason: the comments still go out, and the message says the summary is missing.
	badGateway := errors.New("GitHub general comment failed: 502 Bad Gateway")
	p = &fakePoster{summaryErr: badGateway}
	perr = s.postReviewResults(context.Background(), p, "1", reviewWith(2), nil, "1", "", false)
	if perr == nil || p.posted != 2 || !perr.SummaryFailed || perr.Kind() != "partial" || !strings.Contains(perr.StageMessage(), "not the summary") {
		t.Fatalf("summary failed: posted=%d perr=%+v msg=%q", p.posted, perr, perr.StageMessage())
	}

	// Nothing allowed: no permission.
	forbidden := errors.New("GitHub general comment failed: 403 Forbidden")
	p = &fakePoster{summaryErr: forbidden, failAt: map[int]error{0: forbidden}}
	perr = s.postReviewResults(context.Background(), p, "1", reviewWith(1), nil, "1", "", false)
	if perr == nil || perr.Kind() != "permission" {
		t.Fatalf("permission: %+v", perr)
	}

	// Nothing posted for another reason.
	p = &fakePoster{summaryErr: rateLimited, failAt: map[int]error{0: rateLimited}}
	perr = s.postReviewResults(context.Background(), p, "1", reviewWith(1), nil, "1", "", false)
	if perr == nil || perr.Kind() != "failed" {
		t.Fatalf("failed: %+v", perr)
	}
}

func TestPostingErrorMixedReasonsIsNotPermission(t *testing.T) {
	// Summary 403, comments 429: nothing reached the PR, but it isn't purely a permission problem, so no
	// "install the app" advice; the reason comes from the comments (rate limit).
	e := &PostingError{
		SummaryFailed: true,
		SummaryErr:    errors.New("failed to post summary comment: GitHub general comment failed: 403 Forbidden"),
		CommentsErr:   errors.New("API request failed with status 429"),
		Total:         3,
	}
	e.First = e.CommentsErr
	if e.Kind() != "failed" || PostingReason(e.First) != "the Git provider's rate limit" {
		t.Fatalf("kind %q reason %q", e.Kind(), PostingReason(e.First))
	}
}

func TestPostingReasonRecognisesGiteaRateLimit(t *testing.T) {
	if got := PostingReason(errors.New("gitea inline review comment failed (429): Too Many Requests")); got != "the Git provider's rate limit" {
		t.Fatalf("got %q", got)
	}
}
