package securitystandards

import "testing"

func TestCleanTitle(t *testing.T) {
	cases := map[string]string{
		"Verify output escaping protects against XSS. ([C4](https://owasp.org/www-project-proactive-controls/#div-numbering))": "Verify output escaping protects against XSS.",
		"Verify parameterized queries. ([C3, C4](https://owasp.org/www-project-proactive-controls/#div-numbering))":            "Verify parameterized queries.",
		"Injection": "Injection",
		"See [the spec](https://example.com) for details": "See the spec for details",
	}
	for in, want := range cases {
		if got := CleanTitle(in); got != want {
			t.Errorf("CleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPDFListsAllReviewedCommits(t *testing.T) {
	var commits []ReviewedCommit
	for i := 0; i < 15; i++ {
		commits = append(commits, ReviewedCommit{Ref: "abcdef0123456789abcdef0123456789abcdef0" + string(rune('a'+i%6)), Type: "commit"})
	}
	c := &Certificate{Payload: CertificatePayload{
		Result: ResultNoViolations,
		Review: CertificateReview{ID: 1, Repository: "acme/x", CommitHash: commits[14].Ref,
			Commits: append(commits, ReviewedCommit{Ref: "e5a2c10b77f3d9a41c08..9f3c2ab41d7e5b60aa13", Type: "range"})},
	}}
	out, err := RenderCertificatePDF(c, "https://example.test/verify")
	if err != nil || len(out) == 0 {
		t.Fatalf("render failed: %v", err)
	}
}

func TestFormatAppVersion(t *testing.T) {
	cases := []struct {
		version, commit, rev string
		modified             bool
		want                 string
	}{
		{"1.6.0", "a1b2c3d", "", false, "1.6.0 (a1b2c3d)"},
		{"1.6.0-dev+a1b2c3d", "a1b2c3d", "", false, "1.6.0-dev+a1b2c3d"},
		{"development", "unknown", "0123456789abcdef", false, "development (commit 01234567)"},
		{"development", "unknown", "0123456789abcdef", true, "development (commit 01234567, uncommitted changes)"},
		{"", "", "", false, "development"},
		{"development", "unknown", "", false, "development"},
	}
	for _, c := range cases {
		if got := formatAppVersion(c.version, c.commit, c.rev, c.modified); got != c.want {
			t.Errorf("formatAppVersion(%q,%q,%q,%v) = %q, want %q", c.version, c.commit, c.rev, c.modified, got, c.want)
		}
	}
}
