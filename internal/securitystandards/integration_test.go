package securitystandards

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"

	_ "github.com/lib/pq"
	"github.com/livereview/pkg/models"
)

// Runs only when SECSTD_TEST_DB points at a scratch database that has the
// security_standards migration applied (never point it at a real database).
func TestIntegrationCatalogResolveMap(t *testing.T) {
	url := os.Getenv("SECSTD_TEST_DB")
	if url == "" {
		t.Skip("SECSTD_TEST_DB not set")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	seedFixtures(t, db)

	for i := 0; i < 2; i++ { // idempotent
		if err := EnsureCatalog(ctx, db); err != nil {
			t.Fatalf("EnsureCatalog run %d: %v", i, err)
		}
	}

	var owasp21 int64
	if err := db.QueryRow(`SELECT id FROM security_standards WHERE slug='owasp-top10-2021'`).Scan(&owasp21); err != nil {
		t.Fatal(err)
	}
	var pci int64
	if err := db.QueryRow(`SELECT id FROM security_standards WHERE slug='pci-dss-v4.0.1'`).Scan(&pci); err != nil {
		t.Fatal(err)
	}

	db.Exec(`DELETE FROM org_security_standards; DELETE FROM repo_security_standards`)
	// No layers: everything off.
	eff, err := ResolveEffective(ctx, db, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(EnabledOnly(eff)) != 0 {
		t.Fatal("expected nothing enabled")
	}

	// Org enables OWASP 2021; repo 1 enables PCI; org 2 unaffected.
	db.Exec(`DELETE FROM org_security_standards; DELETE FROM repo_security_standards`)
	db.Exec(`INSERT INTO org_security_standards(org_id,standard_id,enabled) VALUES (1,$1,true)`, owasp21)
	db.Exec(`INSERT INTO repo_security_standards(org_id,repository_id,standard_id,mode) VALUES (1,1,$1,'enabled')`, pci)

	eff, _ = ResolveEffective(ctx, db, 1, 1)
	en := EnabledOnly(eff)
	if len(en) != 2 {
		t.Fatalf("org1/repo1 want 2 enabled, got %d", len(en))
	}
	other, _ := ResolveEffective(ctx, db, 2, 2)
	if len(EnabledOnly(other)) != 0 {
		t.Fatal("tenant leak: org 2 sees org 1's standards")
	}
	// A repo from another org must not contribute its overrides.
	cross, _ := ResolveEffective(ctx, db, 2, 1)
	if len(EnabledOnly(cross)) != 0 {
		t.Fatal("tenant leak: repo override applied across orgs")
	}

	// CWE-89 maps to OWASP A03:2021 and PCI 6.2.4 (derived) when both enabled.
	refs, err := MapCWE(ctx, db, 89, en)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range refs {
		got[r.StandardSlug+"/"+r.ControlRef] = true
	}
	if !got["owasp-top10-2021/A03:2021"] || !got["pci-dss-v4.0.1/6.2.4"] {
		t.Fatalf("unexpected refs: %v", got)
	}
	// Disabled standards are not claimed.
	only, _ := MapCWE(ctx, db, 89, en[:1])
	for _, r := range only {
		if r.StandardID != en[0].ID {
			t.Fatal("mapped into a standard that is not enabled")
		}
	}
	if none, _ := MapCWE(ctx, db, 99999, en); len(none) != 0 {
		t.Fatal("unknown CWE must yield no controls")
	}
}

func TestIntegrationFindingsReportCertificate(t *testing.T) {
	url := os.Getenv("SECSTD_TEST_DB")
	if url == "" {
		t.Skip("SECSTD_TEST_DB not set")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	seedFixtures(t, db)
	if err := EnsureCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
	db.Exec(`DELETE FROM org_security_standards; DELETE FROM repo_security_standards`)
	var owasp21 int64
	db.QueryRow(`SELECT id FROM security_standards WHERE slug='owasp-top10-2021'`).Scan(&owasp21)
	db.Exec(`INSERT INTO org_security_standards(org_id,standard_id,enabled) VALUES (1,$1,true)`, owasp21)

	var reviewID int64
	if err := db.QueryRow(`INSERT INTO reviews(org_id,repository,commit_hash,pr_mr_url,status) VALUES (1,'acme/app','abc123','https://x/pr/1','completed') RETURNING id`).Scan(&reviewID); err != nil {
		t.Fatal(err)
	}
	var otherOrgReview int64
	db.QueryRow(`INSERT INTO reviews(org_id,repository,status) VALUES (2,'other/app','completed') RETURNING id`).Scan(&otherOrgReview)

	sc, err := BuildContext(ctx, db, 1, 0)
	if err != nil || sc == nil {
		t.Fatalf("BuildContext: %v %v", sc, err)
	}
	comments := []*models.ReviewComment{
		{FilePath: "db.go", Line: 10, Severity: models.SeverityCritical, CWE: []int{89}},
		{FilePath: "x.go", Line: 2, Severity: models.SeverityWarning, CWE: []int{99999}},
	}
	for _, c := range comments {
		for _, cwe := range c.CWE {
			for _, r := range sc.MapCWE(cwe) {
				r.CWE = cwe
				c.SecurityRefs = append(c.SecurityRefs, r)
			}
		}
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := PersistFindings(ctx, db, 1, reviewID, sc, comments); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := LoadReviewReport(ctx, db, 1, reviewID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Result != ResultViolations || len(rep.Violations) == 0 || len(rep.Unmapped) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if _, err := LoadReviewReport(ctx, db, 1, otherOrgReview); err != ErrReviewNotFound {
		t.Fatalf("tenant leak: org 1 read org 2 review: %v", err)
	}

	// --- false-positive triage: attributed, reasoned, append-only, org-scoped ---
	var uid int64
	if err := db.QueryRow(`INSERT INTO users (email, password_hash, first_name, last_name)
		VALUES ('triager@example.test','x','Tri','Ager') ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	openBefore := len(rep.Violations)
	triage := func(orgID, rid int64, in TriageInput) (*TriageEntry, error) {
		tx, _ := db.BeginTx(ctx, nil)
		defer tx.Rollback()
		e, err := SetTriage(ctx, tx, orgID, rid, uid, in)
		if err != nil {
			return nil, err
		}
		return e, tx.Commit()
	}
	fp := TriageInput{FilePath: "db.go", Line: 10, CWE: 89, Status: TriageFalsePositive, Reason: "query is parameterised upstream"}
	if _, err := triage(1, reviewID, TriageInput{FilePath: "db.go", Line: 10, CWE: 89, Status: TriageFalsePositive}); err != ErrReasonRequired {
		t.Fatalf("reason must be required: %v", err)
	}
	if _, err := triage(1, reviewID, TriageInput{FilePath: "nope.go", Line: 1, CWE: 89, Status: TriageFalsePositive, Reason: "x"}); err != ErrFindingNotFound {
		t.Fatalf("unknown finding must be rejected: %v", err)
	}
	if _, err := triage(2, reviewID, fp); err != ErrFindingNotFound {
		t.Fatalf("tenant leak: org 2 triaged org 1's finding: %v", err)
	}
	if _, err := triage(1, reviewID, fp); err != nil {
		t.Fatal(err)
	}
	rep2, err := LoadReviewReport(ctx, db, 1, reviewID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep2.Violations) != 0 || rep2.Result != ResultNoViolations || len(rep2.FalsePositives) != 1 {
		t.Fatalf("dismissed finding must leave violations (had %d): %+v", openBefore, rep2)
	}
	if got := rep2.FalsePositives[0]; got.MarkedBy.Email != "triager@example.test" || got.MarkedBy.Name != "Tri Ager" ||
		got.Reason == "" || got.MarkedAt == "" || len(got.Rules) == 0 {
		t.Fatalf("false positive lacks attribution: %+v", got)
	}
	if rep2.Standards[0].Violations != 0 || rep2.Standards[0].Result != ResultNoViolations {
		t.Fatalf("counters must exclude dismissed findings: %+v", rep2.Standards[0])
	}
	if _, err := db.Exec(`DELETE FROM security_finding_triage`); err == nil {
		t.Fatal("security_finding_triage must be append-only")
	}
	hist, _ := LoadTriageHistory(ctx, db, 1, reviewID)
	if len(hist) != 1 {
		t.Fatalf("history: %+v", hist)
	}

	cert, err := IssueCertificate(ctx, db, 1, reviewID, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := PublicKeys(ctx, db)
	loaded, err := GetCertificate(ctx, db, 1, cert.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v := VerifyCertificate(loaded, keys); !v.Valid {
		t.Fatalf("stored cert failed verification after JSONB round trip: %s", v.Reason)
	}
	if _, err := GetCertificate(ctx, db, 2, cert.ID); err == nil {
		t.Fatal("tenant leak: org 2 read org 1 certificate")
	}
	if _, err := db.Exec(`UPDATE scan_certificates SET payload = '{}'::jsonb WHERE id = $1`, cert.ID); err == nil {
		t.Fatal("scan_certificates must be append-only")
	}
	if len(cert.Payload.FalsePositives) != 1 || cert.Payload.Result != ResultNoViolations {
		t.Fatalf("certificate must carry the attributed false positive: %+v", cert.Payload)
	}
	// Reopening makes the violation count again (latest decision wins) and keeps history.
	if _, err := triage(1, reviewID, TriageInput{FilePath: "db.go", Line: 10, CWE: 89, Status: TriageOpen, Reason: "was wrong"}); err != nil {
		t.Fatal(err)
	}
	if rep3, _ := LoadReviewReport(ctx, db, 1, reviewID); len(rep3.Violations) != openBefore || len(rep3.FalsePositives) != 0 {
		t.Fatalf("reopen must restore the violation: %+v", rep3)
	}
	if _, err := IssueCertificate(ctx, db, 1, otherOrgReview, 0, nil); err == nil {
		t.Fatal("must not certify a review that was never checked")
	}
}

func TestIntegrationCatalogReleases(t *testing.T) {
	url := os.Getenv("SECSTD_TEST_DB")
	if url == "" {
		t.Skip("SECSTD_TEST_DB not set")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := EnsureCatalog(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM security_catalog_releases WHERE source='embedded'`).Scan(&n)
	if n != 1 {
		t.Fatalf("seed must be recorded exactly once, got %d", n)
	}
	rel, err := CurrentRelease(ctx, db)
	if err != nil || rel.SHA256 == "" {
		t.Fatalf("CurrentRelease: %+v %v", rel, err)
	}
	// An imported release (here: a trimmed catalog) is recorded and becomes current.
	f, _ := LoadEmbeddedCatalog()
	f.GeneratedAt = "import-test"
	f.Standards = f.Standards[:1]
	raw, _ := json.Marshal(f)
	if err := ImportCatalog(ctx, db, raw, 0); err != nil {
		t.Fatal(err)
	}
	cur, _ := CurrentRelease(ctx, db)
	if cur.Version != "import-test" || cur.Source != "import" || cur.ID == rel.ID {
		t.Fatalf("import not current: %+v", cur)
	}
	if err := ImportCatalog(ctx, db, []byte(`{"standards":[{"slug":"x"}]}`), 0); err == nil {
		t.Fatal("invalid catalog must be rejected")
	}
	// Restore full embedded content for later tests in this DB.
	db.Exec(`DELETE FROM security_catalog_releases WHERE source='embedded'`)
	if err := EnsureCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
}
