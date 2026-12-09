// Command seed_e2e inserts deterministic security-standards review fixtures
// (one review with violations, one clean) into a SCRATCH database, using the
// production code path (BuildContext + PersistFindings) so the UI/API can be
// exercised without an LLM. It refuses to run unless the database name
// contains "scratch" so it can never touch a real instance.
//
//	go run ./scripts/securitystandards/seed_e2e -db "$URL" -org 3
//
// Enable the standards for the org (Settings, or the API) BEFORE seeding;
// the fixtures check whatever is enabled at that moment.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"strings"

	_ "github.com/lib/pq"

	"github.com/livereview/internal/securitystandards"
	"github.com/livereview/pkg/models"
)

func main() {
	dbURL := flag.String("db", "", "scratch database URL")
	orgID := flag.Int64("org", 0, "org id to seed")
	badID := flag.Int64("bad", 0, "re-seed this existing review id (violations fixture) instead of inserting")
	cleanID := flag.Int64("clean", 0, "re-seed this existing review id (clean fixture) instead of inserting")
	flag.Parse()
	u, err := url.Parse(*dbURL)
	if err != nil || !strings.Contains(strings.TrimPrefix(u.Path, "/"), "scratch") {
		log.Fatal("refusing: database name must contain 'scratch'")
	}
	if *orgID <= 0 {
		log.Fatal("-org required")
	}
	db, err := sql.Open("postgres", *dbURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	if _, err := db.Exec(`INSERT INTO integration_tokens (provider, provider_app_id, access_token, connection_name, provider_url, org_id)
		SELECT 'github','e2e','t','e2e','https://github.com',$1
		WHERE NOT EXISTS (SELECT 1 FROM integration_tokens WHERE org_id=$1 AND connection_name='e2e')`, *orgID); err != nil {
		log.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO repositories (org_id, connector_id, provider, provider_repo_id, full_name, name, web_url)
		SELECT $1, (SELECT id FROM integration_tokens WHERE org_id=$1 AND connection_name='e2e'), 'github', 'e2e-1', 'acme/payments', 'payments', 'https://github.com/acme/payments'
		WHERE NOT EXISTS (SELECT 1 FROM repositories WHERE org_id=$1 AND full_name='acme/payments')`, *orgID); err != nil {
		log.Fatal(err)
	}
	var repoID int64
	if err := db.QueryRow(`SELECT id FROM repositories WHERE org_id=$1 AND full_name='acme/payments'`, *orgID).Scan(&repoID); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("repository acme/payments id=%d\n", repoID)

	sc, err := securitystandards.BuildContext(ctx, db, *orgID, repoID)
	if err != nil || sc == nil {
		log.Fatalf("no standards enabled for org %d (enable some first): %v", *orgID, err)
	}

	// Mirrors review.enrichSecurityRefs: each ref records the CWE that produced it.
	mk := func(file string, line int, sev, content string, cwe int, suggestions ...string) *models.ReviewComment {
		refs := sc.MapCWE(cwe)
		out := make([]models.SecurityRef, 0, len(refs))
		for _, r := range refs {
			r.CWE = cwe
			out = append(out, r)
		}
		return &models.ReviewComment{
			FilePath: file, Line: line, Severity: models.CommentSeverity(sev),
			Content: content, Confidence: "high", Type: "vulnerability", Category: "security",
			Suggestions: suggestions, CWE: []int{cwe}, SecurityRefs: out,
		}
	}
	plain := func(file string, line int, sev, typ, cat, content string) *models.ReviewComment {
		return &models.ReviewComment{FilePath: file, Line: line, Severity: models.CommentSeverity(sev),
			Content: content, Confidence: "medium", Type: typ, Category: cat}
	}
	ensure := func(existing int64, pr, commit string) int64 {
		if existing > 0 {
			return existing
		}
		var id int64
		if err := db.QueryRow(`INSERT INTO reviews (org_id, repository, commit_hash, pr_mr_url, status)
			VALUES ($1,'acme/payments',$2,$3,'completed') RETURNING id`, *orgID, commit, pr).Scan(&id); err != nil {
			log.Fatal(err)
		}
		return id
	}
	// store writes the diff + result the Findings tab renders (same keys the
	// review worker writes: preloaded_changes, review_result).
	store := func(id int64, title, branch, author string, diffs []models.CodeDiff, res map[string]interface{}) {
		// The review loader scans these as non-null strings; a real review always has them.
		if _, err := db.Exec(`UPDATE reviews SET branch=$1, provider='github', mr_title=$2, user_email=$3,
			author_name=$4, author_username=$5, trigger_type='manual',
			started_at=now()-interval '3 minutes', completed_at=now()-interval '2 minutes'
			WHERE id=$6 AND org_id=$7`, branch, title, "athreyac5@gmail.com", author, "athreya", id, *orgID); err != nil {
			log.Fatal(err)
		}
		raw, err := json.Marshal(map[string]interface{}{"preloaded_changes": diffs, "review_result": res})
		if err != nil {
			log.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE reviews SET metadata = COALESCE(metadata,'{}'::jsonb) || $1::jsonb WHERE id=$2 AND org_id=$3`, raw, id, *orgID); err != nil {
			log.Fatal(err)
		}
	}

	// ---- PR #17: payments refactor with five real weaknesses ----
	ordersD, ordersL := hunk(80, 80,
		" func (h *Handler) ListOrders(w http.ResponseWriter, r *http.Request) {",
		"-	rows, err := h.db.Query(\"SELECT id, total FROM orders WHERE customer_id = $1\", customerID(r))",
		"+	status := r.URL.Query().Get(\"status\")",
		"+	q := \"SELECT id, total FROM orders WHERE customer_id = \" + customerID(r) +",
		"+		\" AND status = '\" + status + \"'\"~sqli",
		"+	rows, err := h.db.Query(q)~noerr",
		" 	if err != nil {",
		" 		http.Error(w, \"query failed\", 500)",
		" 		return",
		" 	}")
	renderD, renderL := hunk(36, 36,
		" func (v *View) Greeting(w http.ResponseWriter, r *http.Request) {",
		" 	name := r.URL.Query().Get(\"name\")",
		"-	fmt.Fprintf(w, \"<h1>Hello, %s</h1>\", html.EscapeString(name))",
		"+	w.Header().Set(\"Content-Type\", \"text/html\")",
		"+	fmt.Fprintf(w, \"<h1>Hello, %s</h1>\", name)~xss",
		" }")
	keysD, keysL := hunk(8, 8,
		" package config",
		" ",
		" const (",
		"-	stripeKey = \"\" // loaded from env",
		"+	stripeKey = \"sk_"+"live_51Hk2LmEXAMPLEexampleEXAMPLE0000\"~secret",
		" 	region    = \"eu-west-1\"",
		" )")
	fetchD, fetchL := hunk(24, 24,
		" func Fetch(w http.ResponseWriter, r *http.Request) {",
		"+	target := r.URL.Query().Get(\"url\")",
		"+	resp, err := http.Get(target)~ssrf",
		"+	if err != nil {",
		"+		http.Error(w, err.Error(), 502)",
		"+		return",
		"+	}",
		"+	defer resp.Body.Close()",
		" 	io.Copy(w, resp.Body)",
		" }")
	oddD, oddL := hunk(1, 1,
		" package util",
		" ",
		"+var emailRe = regexp.MustCompile(`^([a-zA-Z0-9]+)*@example\\.com$`)~redos",
		" ",
		" func IsExampleMail(s string) bool { return emailRe.MatchString(s) }")

	diffs := []models.CodeDiff{
		{FilePath: "api/orders.go", FileType: "go", Hunks: []models.DiffHunk{ordersD}},
		{FilePath: "web/render.go", FileType: "go", Hunks: []models.DiffHunk{renderD}},
		{FilePath: "config/keys.go", FileType: "go", Hunks: []models.DiffHunk{keysD}},
		{FilePath: "net/fetch.go", FileType: "go", IsNew: true, Hunks: []models.DiffHunk{fetchD}},
		{FilePath: "util/odd.go", FileType: "go", IsNew: true, Hunks: []models.DiffHunk{oddD}},
	}
	comments := []*models.ReviewComment{
		mk("api/orders.go", ordersL["sqli"], "critical",
			"SQL injection. The `status` query parameter is concatenated straight into the SQL string, so a request like `?status=x' OR '1'='1` returns every customer's orders. The previous version used a bound parameter; this change drops it.",
			89, "rows, err := h.db.Query(\"SELECT id, total FROM orders WHERE customer_id = $1 AND status = $2\", customerID(r), status)"),
		plain("api/orders.go", ordersL["noerr"], "warning", "bug", "error-handling",
			"`status` is not validated against the known order states. Rejecting unknown values early gives callers a clear 400 instead of an empty list."),
		mk("web/render.go", renderL["xss"], "critical",
			"Reflected XSS. `html.EscapeString` was removed, so `?name=<script>...` is written into an HTML response unescaped.",
			79, "fmt.Fprintf(w, \"<h1>Hello, %s</h1>\", html.EscapeString(name))"),
		mk("config/keys.go", keysL["secret"], "critical",
			"Hard-coded credential. A live Stripe secret key is committed to source. Treat it as leaked: rotate it, and load it from the environment or a secret manager.",
			798, "stripeKey = os.Getenv(\"STRIPE_SECRET_KEY\")"),
		mk("net/fetch.go", fetchL["ssrf"], "warning",
			"Server-side request forgery. The handler fetches any URL the caller supplies, including cloud metadata endpoints (`169.254.169.254`) and internal services. Restrict to an allowlist of hosts and block private address ranges.",
			918),
		mk("util/odd.go", oddL["redos"], "info",
			"Catastrophic backtracking. `([a-zA-Z0-9]+)*` is a nested quantifier; a long run of letters with no `@` makes matching exponential. Use `^[a-zA-Z0-9]+@example\\.com$`.",
			1333, "var emailRe = regexp.MustCompile(`^[a-zA-Z0-9]+@example\\.com$`)"),
	}
	bad := ensure(*badID, "https://github.com/acme/payments/pull/17", "9f3c2ab41d")
	store(bad, "Add order status filter, URL fetch proxy and Stripe config", "feat/order-status-filter", "Athreya", diffs, map[string]interface{}{
		"summary": "Adds order filtering by status, a URL-fetch proxy and an email matcher, and moves the Stripe key into config.\n\n" +
			"**Security:** five issues found - SQL injection in `api/orders.go`, reflected XSS in `web/render.go`, a committed Stripe secret in `config/keys.go`, SSRF in `net/fetch.go` and a ReDoS-prone regex in `util/odd.go`.",
		"comments": comments,
	})
	if err := securitystandards.PersistFindings(ctx, db, *orgID, bad, sc, comments); err != nil {
		log.Fatal(err)
	}

	addCommits := func(id int64, refs ...string) {
		for _, r := range refs {
			typ := "commit"
			if strings.Contains(r, "..") {
				typ = "range"
			}
			if _, err := db.Exec(`INSERT INTO review_commits (review_id, org_id, ref, ref_type) VALUES ($1,$2,$3,$4) ON CONFLICT (review_id, ref) DO NOTHING`, id, *orgID, r, typ); err != nil {
				log.Fatal(err)
			}
		}
	}
	addCommits(bad, "4d1e9a07c3b2", "a83f5c12e9d4", "9f3c2ab41d7e", "e5a2c10b77f3d9a41c08..9f3c2ab41d7e5b60aa13")

	// ---- PR #18: clean change with a diff and a summary, no findings ----
	cleanD, cleanL := hunk(14, 14,
		" func (s *Service) Refund(ctx context.Context, id int64) error {",
		"-	_, err := s.db.Exec(\"UPDATE orders SET status = 'refunded' WHERE id = $1\", id)",
		"+	res, err := s.db.ExecContext(ctx, \"UPDATE orders SET status = 'refunded' WHERE id = $1 AND status = 'paid'\", id)",
		" 	if err != nil {",
		"-		return err",
		"+		return fmt.Errorf(\"refund order %d: %w\", id, err)~wrap",
		" 	}",
		"+	if n, _ := res.RowsAffected(); n == 0 {",
		"+		return ErrNotRefundable",
		"+	}",
		" 	return nil",
		" }")
	testD, testL := hunk(1, 1,
		" package payments",
		" ",
		"+func TestRefundOnlyWhenPaid(t *testing.T) {",
		"+	svc := newTestService(t)",
		"+	id := svc.mustCreateOrder(t, \"paid\")",
		"+	if err := svc.Refund(context.Background(), id); err != nil {",
		"+		t.Fatalf(\"refund of paid order: %v\", err)",
		"+	}",
		"+	if err := svc.Refund(context.Background(), id); !errors.Is(err, ErrNotRefundable) {~second",
		"+		t.Fatalf(\"second refund should be rejected, got %v\", err)",
		"+	}",
		"+}")
	logD, logL := hunk(40, 40,
		" func (s *Service) audit(ctx context.Context, id int64, action string) {",
		"-	log.Printf(\"order %d: %s\", id, action)",
		"+	s.log.InfoContext(ctx, \"order audit\", \"order_id\", id, \"action\", action)~slog",
		" }")
	cleanDiffs := []models.CodeDiff{
		{FilePath: "payments/refund.go", FileType: "go", Hunks: []models.DiffHunk{cleanD}},
		{FilePath: "payments/refund_test.go", FileType: "go", IsNew: true, Hunks: []models.DiffHunk{testD}},
		{FilePath: "payments/audit.go", FileType: "go", Hunks: []models.DiffHunk{logD}},
	}
	cleanComments := []*models.ReviewComment{
		plain("payments/refund.go", cleanL["wrap"], "info", "suggestion", "maintainability",
			"Nice use of %w. Consider exporting ErrNotRefundable so callers can match it with errors.Is."),
		plain("payments/refund_test.go", testL["second"], "info", "suggestion", "testing",
			"Good coverage of the double-refund case. A table-driven test over order states (pending, paid, refunded) would make the rule easier to extend."),
		plain("payments/audit.go", logL["slog"], "info", "suggestion", "observability",
			"Structured logging is a good change. Consider also recording the acting user id so audit lines can be correlated with requests."),
	}
	clean := ensure(*cleanID, "https://github.com/acme/payments/pull/18", "1b7e55c0aa")
	store(clean, "Make refunds idempotent", "fix/refund-idempotent", "Athreya", cleanDiffs, map[string]interface{}{
		"summary":  "Makes refunds idempotent: the update is now conditional on `status = 'paid'`, uses the request context and wraps errors with the order id. Adds a test for the double-refund case and moves audit logging to structured logs. No security issues found.",
		"comments": cleanComments,
	})
	if err := securitystandards.PersistFindings(ctx, db, *orgID, clean, sc, cleanComments); err != nil {
		log.Fatal(err)
	}
	addCommits(clean, "1b7e55c0aa31", "7c40e2d9b815a3f60e22..1b7e55c0aa31f84d09c7")
	fmt.Printf("seeded: violations review id=%d, clean review id=%d\n", bad, clean)
}

// hunk builds a DiffHunk from unified-diff body lines. A trailing "~tag" on a
// line is stripped and recorded, and the returned map gives that line's NEW
// file line number, so comments can anchor on exact lines.
func hunk(oldStart, newStart int, lines ...string) (models.DiffHunk, map[string]int) {
	tags := map[string]int{}
	oldN, newN := 0, 0
	body := make([]string, 0, len(lines))
	for _, l := range lines {
		tag := ""
		if i := strings.LastIndex(l, "~"); i >= 0 && !strings.ContainsAny(l[i+1:], " ()\"") {
			tag, l = l[i+1:], l[:i]
		}
		switch l[0] {
		case '-':
			oldN++
		case '+':
			newN++
			if tag != "" {
				tags[tag] = newStart + newN - 1
			}
		default:
			oldN++
			newN++
			if tag != "" {
				tags[tag] = newStart + newN - 1
			}
		}
		body = append(body, l)
	}
	return models.DiffHunk{OldStartLine: oldStart, OldLineCount: oldN, NewStartLine: newStart, NewLineCount: newN,
		Content: strings.Join(body, "\n")}, tags
}
