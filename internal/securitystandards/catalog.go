package securitystandards

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"
)

//go:embed data/catalog.json
var catalogJSON []byte

// Mapping bases.
const (
	BasisOfficial = "official"
	BasisDerived  = "derived"
)

// CatalogFile is the embedded, versioned seed (data/catalog.json), generated
// by scripts/securitystandards/build_catalog.py from the cited primary-source
// extracts in data/sources/.
type CatalogFile struct {
	GeneratedAt string            `json:"generated_at"`
	Standards   []CatalogStandard `json:"standards"`
}

type CatalogStandard struct {
	Slug      string           `json:"slug"`
	Name      string           `json:"name"`
	Version   string           `json:"version"`
	Publisher string           `json:"publisher"`
	SourceURL string           `json:"source_url"`
	Coverage  string           `json:"coverage"`
	Controls  []CatalogControl `json:"controls"`
}

type CatalogControl struct {
	Ref       string           `json:"control_ref"`
	Title     string           `json:"title"`
	SourceURL string           `json:"source_url"`
	Mappings  []CatalogMapping `json:"mappings"`
}

type CatalogMapping struct {
	CWE            int    `json:"cwe"`
	Basis          string `json:"basis"`
	DerivationNote string `json:"derivation_note"`
	Source         string `json:"source"`
	SourceVersion  string `json:"source_version"`
	VettedAt       string `json:"vetted_at"` // RFC3339
	VettedBy       string `json:"vetted_by"`
}

// LoadEmbeddedCatalog parses and validates the embedded catalog.
func LoadEmbeddedCatalog() (*CatalogFile, error) {
	var f CatalogFile
	if err := json.Unmarshal(catalogJSON, &f); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate enforces the vetting contract: every mapping cites its source,
// version, who vetted it and when; derived mappings carry a rationale.
func (f *CatalogFile) Validate() error {
	seenSlug := map[string]bool{}
	for _, s := range f.Standards {
		if s.Slug == "" || s.Name == "" || s.Version == "" || s.SourceURL == "" {
			return fmt.Errorf("standard %q: slug/name/version/source_url required", s.Slug)
		}
		if s.Coverage != "full" && s.Coverage != "partial" {
			return fmt.Errorf("standard %s: invalid coverage %q", s.Slug, s.Coverage)
		}
		if seenSlug[s.Slug] {
			return fmt.Errorf("duplicate standard slug %s", s.Slug)
		}
		seenSlug[s.Slug] = true
		seenRef := map[string]bool{}
		for _, c := range s.Controls {
			if c.Ref == "" || c.Title == "" || !strings.HasPrefix(c.SourceURL, "http") {
				return fmt.Errorf("%s/%s: control_ref, title and http source_url required", s.Slug, c.Ref)
			}
			if seenRef[c.Ref] {
				return fmt.Errorf("%s: duplicate control %s", s.Slug, c.Ref)
			}
			seenRef[c.Ref] = true
			seenCWE := map[int]bool{}
			for _, m := range c.Mappings {
				where := fmt.Sprintf("%s/%s CWE-%d", s.Slug, c.Ref, m.CWE)
				if m.CWE <= 0 || seenCWE[m.CWE] {
					return fmt.Errorf("%s: invalid or duplicate cwe", where)
				}
				seenCWE[m.CWE] = true
				if m.Basis != BasisOfficial && m.Basis != BasisDerived {
					return fmt.Errorf("%s: invalid basis %q", where, m.Basis)
				}
				if m.Basis == BasisDerived && strings.TrimSpace(m.DerivationNote) == "" {
					return fmt.Errorf("%s: derived mapping needs derivation_note", where)
				}
				if m.Source == "" || m.SourceVersion == "" || m.VettedBy == "" {
					return fmt.Errorf("%s: source, source_version and vetted_by required", where)
				}
				if _, err := time.Parse(time.RFC3339, m.VettedAt); err != nil {
					return fmt.Errorf("%s: vetted_at must be RFC3339", where)
				}
			}
		}
	}
	return nil
}

// CatalogRelease identifies the catalog content currently stored in the DB.
type CatalogRelease struct {
	ID      int64  `json:"id"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Source  string `json:"source"`
}

// CurrentRelease returns the most recently loaded catalog release.
func CurrentRelease(ctx context.Context, db *sql.DB) (*CatalogRelease, error) {
	var r CatalogRelease
	err := db.QueryRowContext(ctx, `
		SELECT id, version, content_sha256, source FROM security_catalog_releases
		ORDER BY id DESC LIMIT 1`).Scan(&r.ID, &r.Version, &r.SHA256, &r.Source)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// EnsureCatalog bootstraps the database from the embedded seed. The database
// is the source of truth: the seed is applied only when its content hash has
// never been loaded, and each load is recorded as a catalog release. Safe to
// run at every startup (no-op when the hash is already recorded).
func EnsureCatalog(ctx context.Context, db *sql.DB) error {
	return importCatalog(ctx, db, catalogJSON, "embedded", nil)
}

// ImportCatalog loads a catalog document (same schema as the embedded seed)
// into the database as a new release, without a redeploy.
func ImportCatalog(ctx context.Context, db *sql.DB, raw []byte, loadedBy int64) error {
	return importCatalog(ctx, db, raw, "import", &loadedBy)
}

func importCatalog(ctx context.Context, db *sql.DB, raw []byte, source string, loadedBy *int64) error {
	var f CatalogFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("parse catalog: %w", err)
	}
	if err := f.Validate(); err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM security_catalog_releases WHERE content_sha256=$1)`, hash).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	type stdSummary struct {
		Slug     string `json:"slug"`
		Version  string `json:"version"`
		Controls int    `json:"controls"`
		Mappings int    `json:"mappings"`
	}
	summary := []stdSummary{}
	for _, s := range f.Standards {
		ss := stdSummary{Slug: s.Slug, Version: s.Version, Controls: len(s.Controls)}
		for _, c := range s.Controls {
			ss.Mappings += len(c.Mappings)
		}
		summary = append(summary, ss)
	}
	summaryJSON, _ := json.Marshal(summary)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, s := range f.Standards {
		var stdID int64
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO security_standards (slug, name, version, publisher, source_url, coverage)
			VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (slug) DO UPDATE SET name=EXCLUDED.name, version=EXCLUDED.version,
				publisher=EXCLUDED.publisher, source_url=EXCLUDED.source_url, coverage=EXCLUDED.coverage
			RETURNING id`, s.Slug, s.Name, s.Version, s.Publisher, s.SourceURL, s.Coverage).Scan(&stdID); err != nil {
			return fmt.Errorf("upsert standard %s: %w", s.Slug, err)
		}
		for _, c := range s.Controls {
			var ctlID int64
			if err := tx.QueryRowContext(ctx, `
				INSERT INTO security_controls (standard_id, control_ref, title, source_url)
				VALUES ($1,$2,$3,$4)
				ON CONFLICT (standard_id, control_ref) DO UPDATE SET title=EXCLUDED.title, source_url=EXCLUDED.source_url
				RETURNING id`, stdID, c.Ref, c.Title, c.SourceURL).Scan(&ctlID); err != nil {
				return fmt.Errorf("upsert control %s/%s: %w", s.Slug, c.Ref, err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM security_cwe_controls WHERE control_id = $1`, ctlID); err != nil {
				return err
			}
			// One statement per control (not per mapping): over a remote database
			// a round trip per row made startup take minutes.
			if len(c.Mappings) > 0 {
				cwes := make([]int64, 0, len(c.Mappings))
				bases := make([]string, 0, len(c.Mappings))
				notes := make([]string, 0, len(c.Mappings))
				sources := make([]string, 0, len(c.Mappings))
				versions := make([]string, 0, len(c.Mappings))
				vetted := make([]time.Time, 0, len(c.Mappings))
				vettedBy := make([]string, 0, len(c.Mappings))
				for _, m := range c.Mappings {
					vettedAt, _ := time.Parse(time.RFC3339, m.VettedAt)
					cwes = append(cwes, int64(m.CWE))
					bases = append(bases, m.Basis)
					notes = append(notes, m.DerivationNote)
					sources = append(sources, m.Source)
					versions = append(versions, m.SourceVersion)
					vetted = append(vetted, vettedAt)
					vettedBy = append(vettedBy, m.VettedBy)
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO security_cwe_controls
					  (cwe_id, control_id, mapping_basis, derivation_note, mapping_source, mapping_version, vetted_at, vetted_by)
					SELECT t.cwe, $1, t.basis, t.note, t.source, t.version, t.vetted_at, t.vetted_by
					FROM unnest($2::int[], $3::text[], $4::text[], $5::text[], $6::text[], $7::timestamptz[], $8::text[])
					  AS t(cwe, basis, note, source, version, vetted_at, vetted_by)`,
					ctlID, pq.Array(cwes), pq.Array(bases), pq.Array(notes), pq.Array(sources),
					pq.Array(versions), pq.Array(vetted), pq.Array(vettedBy)); err != nil {
					return fmt.Errorf("insert mappings %s/%s: %w", s.Slug, c.Ref, err)
				}
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO security_catalog_releases (version, content_sha256, source, standards, loaded_by)
		VALUES ($1,$2,$3,$4,$5)`, f.GeneratedAt, hash, source, summaryJSON, loadedBy); err != nil {
		return fmt.Errorf("record catalog release: %w", err)
	}
	return tx.Commit()
}
