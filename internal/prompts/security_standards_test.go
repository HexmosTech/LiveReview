package prompts

import (
	"context"
	"strings"
	"testing"

	"github.com/livereview/pkg/models"
)

func TestSecurityStandardsSection(t *testing.T) {
	if got := BuildSecurityStandardsSection(context.Background()); got != "" {
		t.Fatalf("no context should yield empty section, got %q", got)
	}
	ctx := WithSecurityContext(context.Background(), &models.SecurityContext{})
	if got := BuildSecurityStandardsSection(ctx); got != "" {
		t.Fatalf("no standards should yield empty section, got %q", got)
	}
	ctx = WithSecurityContext(context.Background(), &models.SecurityContext{
		Standards: []models.SecurityStandardInfo{{Name: "OWASP Top 10", Version: "2025"}},
	})
	got := BuildSecurityStandardsSection(ctx)
	for _, want := range []string{"OWASP Top 10 2025", `"cwe"`, "Do not mention standard names"} {
		if !strings.Contains(got, want) {
			t.Errorf("section missing %q:\n%s", want, got)
		}
	}
}
