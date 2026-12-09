package prompts

import (
	"context"
	"fmt"
	"strings"

	"github.com/livereview/pkg/models"
)

type securityContextKey struct{}

// WithSecurityContext returns a context carrying the security standards enabled
// for this review, so they can be spliced into AI prompts via
// BuildSecurityStandardsSection.
func WithSecurityContext(ctx context.Context, sc *models.SecurityContext) context.Context {
	return context.WithValue(ctx, securityContextKey{}, sc)
}

// SecurityContextFromContext returns the security context stored in ctx, if any.
func SecurityContextFromContext(ctx context.Context) *models.SecurityContext {
	sc, _ := ctx.Value(securityContextKey{}).(*models.SecurityContext)
	return sc
}

// BuildSecurityStandardsSection returns a "# Security Standards Checks" section,
// or "" when no standards are enabled. It asks the model only for a CWE ID per
// security finding; standard controls are assigned server-side from a vetted
// mapping, so the model must not cite control numbers itself.
func BuildSecurityStandardsSection(ctx context.Context) string {
	sc := SecurityContextFromContext(ctx)
	if sc == nil || len(sc.Standards) == 0 {
		return ""
	}
	names := make([]string, 0, len(sc.Standards))
	for _, s := range sc.Standards {
		names = append(names, fmt.Sprintf("%s %s", s.Name, s.Version))
	}
	var b strings.Builder
	b.WriteString("# Security Standards Checks\n\n")
	b.WriteString("This organization checks code against these security standards: " + strings.Join(names, "; ") + ".\n\n")
	b.WriteString("For every comment that reports a security weakness, add a \"cwe\" field to that comment containing the single most specific MITRE CWE identifier, formatted like \"CWE-89\".\n")
	b.WriteString("- Only set \"cwe\" when the changed code actually exhibits that weakness and you are confident of the CWE. Never guess or pad.\n")
	b.WriteString("- Omit \"cwe\" for comments that are not security weaknesses (style, performance, correctness).\n")
	b.WriteString("- Do not mention standard names, control numbers or compliance status in comment text; the platform assigns those from the CWE.\n\n")
	return b.String()
}
