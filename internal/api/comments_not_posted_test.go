package api

import (
	"testing"

	"github.com/livereview/internal/githubapp"
)

func TestCommentsNotPostedNotice(t *testing.T) {
	s := &Server{}

	// GitHub PR, App configured: names the repo and offers the install.
	s.githubApp = &githubapp.Config{}
	n := s.commentsNotPostedNotice("https://github.com/HexmosTech/LiveReview/pull/50", nil)
	if n["repository"] != "HexmosTech/LiveReview" || n["can_install"] != true {
		t.Fatalf("github with app configured: %+v", n)
	}
	if msg, _ := n["message"].(string); msg == "" || !contains(msg, "HexmosTech/LiveReview") {
		t.Fatalf("message must name the repository: %q", msg)
	}

	// GitHub PR, App not configured on this server: still explains, but no install button.
	s.githubApp = nil
	if n := s.commentsNotPostedNotice("https://github.com/HexmosTech/LiveReview/pull/50", nil); n["can_install"] != false {
		t.Fatalf("no app configured, install must not be offered: %+v", n)
	}

	// Other providers: generic message, never an install button (there is no GitHub App for them).
	s.githubApp = &githubapp.Config{}
	n = s.commentsNotPostedNotice("https://gitlab.com/group/project/-/merge_requests/3", nil)
	if n["can_install"] != false || n["repository"] != nil {
		t.Fatalf("gitlab: %+v", n)
	}
}

func TestCommentsNotPostedNoticeKinds(t *testing.T) {
	s := &Server{githubApp: &githubapp.Config{}}
	pr := "https://github.com/HexmosTech/LiveReview/pull/50"

	// Some comments posted, the rest hit a rate limit: counts and reason, no install button.
	n := s.commentsNotPostedNotice(pr, map[string]interface{}{
		"kind": "partial", "posted": float64(21), "total": float64(25), "short_reason": "the Git provider's rate limit",
	})
	msg, _ := n["message"].(string)
	if n["can_install"] != false || !contains(msg, "21 of 25") || !contains(msg, "rate limit") {
		t.Fatalf("partial: %+v", n)
	}

	// Every comment posted, only the summary failed.
	n = s.commentsNotPostedNotice(pr, map[string]interface{}{"kind": "partial", "posted": float64(5), "total": float64(5)})
	if msg, _ := n["message"].(string); !contains(msg, "summary") {
		t.Fatalf("summary only: %+v", n)
	}

	// Nothing posted for a non-permission reason.
	n = s.commentsNotPostedNotice(pr, map[string]interface{}{"kind": "failed", "short_reason": "the Git provider took too long to respond"})
	if msg, _ := n["message"].(string); n["can_install"] != false || !contains(msg, "took too long") {
		t.Fatalf("failed: %+v", n)
	}

	// Permission (and reviews saved before kinds existed) keeps the GitHub App install offer.
	n = s.commentsNotPostedNotice(pr, map[string]interface{}{"kind": "permission"})
	if n["can_install"] != true {
		t.Fatalf("permission: %+v", n)
	}
}
