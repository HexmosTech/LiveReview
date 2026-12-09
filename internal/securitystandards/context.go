package securitystandards

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"
	"github.com/livereview/pkg/models"
)

// BuildContext resolves the standards enabled for (org, repo) and preloads
// their CWE->control mappings, returning a *models.SecurityContext whose
// MapCWE needs no database. It returns nil (no standards checks) when nothing
// is enabled. repositoryID 0 means no repo scope.
func BuildContext(ctx context.Context, db *sql.DB, orgID, repositoryID int64) (*models.SecurityContext, error) {
	eff, err := ResolveEffective(ctx, db, orgID, repositoryID)
	if err != nil {
		return nil, err
	}
	enabled := EnabledOnly(eff)
	if len(enabled) == 0 {
		return nil, nil
	}

	sc := &models.SecurityContext{}
	ids := make([]int64, 0, len(enabled))
	for _, s := range enabled {
		ids = append(ids, s.ID)
		sc.Standards = append(sc.Standards, models.SecurityStandardInfo{ID: s.ID, Slug: s.Slug, Name: s.Name, Version: s.Version})
	}

	rows, err := db.QueryContext(ctx, `
		SELECT m.cwe_id, st.id, st.slug, st.name, st.version,
		       c.id, c.control_ref, c.title, c.source_url, m.mapping_basis
		FROM security_cwe_controls m
		JOIN security_controls c ON c.id = m.control_id
		JOIN security_standards st ON st.id = c.standard_id
		WHERE st.is_active AND st.id = ANY($1)
		ORDER BY st.id, c.control_ref`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byCWE := map[int][]models.SecurityRef{}
	for rows.Next() {
		var cwe int
		var r models.SecurityRef
		if err := rows.Scan(&cwe, &r.StandardID, &r.StandardSlug, &r.StandardName, &r.Version,
			&r.ControlID, &r.ControlRef, &r.Title, &r.SourceURL, &r.Basis); err != nil {
			return nil, err
		}
		r.Title = CleanTitle(r.Title)
		byCWE[cwe] = append(byCWE[cwe], r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sc.MapCWE = func(cwe int) []models.SecurityRef { return byCWE[cwe] }
	return sc, nil
}

// ResolveRepositoryID best-effort maps a repository full name to its id within
// the org; 0 when unknown (callers then use org-level resolution only).
func ResolveRepositoryID(ctx context.Context, db *sql.DB, orgID int64, fullName string) int64 {
	if fullName == "" {
		return 0
	}
	var id int64
	if err := db.QueryRowContext(ctx,
		`SELECT id FROM repositories WHERE org_id = $1 AND full_name = $2 ORDER BY id LIMIT 1`,
		orgID, fullName).Scan(&id); err != nil {
		return 0
	}
	return id
}

// PersistFindings records one review_security_findings row per (comment, CWE,
// control). A CWE with no mapped control is still recorded (control/standard
// NULL) so the weakness is counted even when no enabled standard covers it.
// Idempotent per review: existing rows are replaced.
func PersistFindings(ctx context.Context, db *sql.DB, orgID, reviewID int64, sc *models.SecurityContext, comments []*models.ReviewComment) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Snapshot which standards were checked (even with zero findings) so a
	// certificate can state exactly what ran, independent of later setting changes.
	if sc != nil {
		snap, err := json.Marshal(map[string]interface{}{
			"security_standards_checked": map[string]interface{}{
				"standards":  sc.Standards,
				"checked_at": time.Now().UTC().Format(time.RFC3339),
				"sources":    []string{"llm"},
			},
		})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE reviews SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb WHERE id = $2 AND org_id = $3`,
			snap, reviewID, orgID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM review_security_findings WHERE org_id = $1 AND review_id = $2 AND source = 'llm'`, orgID, reviewID); err != nil {
		return err
	}
	for _, c := range comments {
		if c == nil || c.IsInternal || len(c.CWE) == 0 {
			continue
		}
		var conf sql.NullInt64
		for _, cwe := range c.CWE {
			wrote := false
			for _, r := range c.SecurityRefs {
				if r.CWE != cwe {
					continue
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO review_security_findings
					  (review_id, org_id, file_path, line_number, cwe_id, control_id, standard_id, severity, confidence, source)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'llm')`,
					reviewID, orgID, c.FilePath, c.Line, cwe, r.ControlID, r.StandardID, string(c.Severity), conf); err != nil {
					return err
				}
				wrote = true
			}
			if !wrote {
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO review_security_findings
					  (review_id, org_id, file_path, line_number, cwe_id, severity, confidence, source)
					VALUES ($1,$2,$3,$4,$5,$6,$7,'llm')`,
					reviewID, orgID, c.FilePath, c.Line, cwe, string(c.Severity), conf); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// ContextForRepo resolves the security context for an org and a repository
// full name (best effort; unknown repos fall back to org-level resolution).
// Failures are non-fatal for reviews: they return (nil, err) and callers log
// and continue without standards checks.
func ContextForRepo(ctx context.Context, db *sql.DB, orgID int64, repoFullName string) (*models.SecurityContext, error) {
	return BuildContext(ctx, db, orgID, ResolveRepositoryID(ctx, db, orgID, repoFullName))
}
