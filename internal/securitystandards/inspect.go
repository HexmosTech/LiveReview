package securitystandards

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrStandardNotFound is returned when the standard id is unknown or inactive.
var ErrStandardNotFound = errors.New("standard not found")

// StandardStats describes the stored catalog for one standard plus how this
// organization's scans have used it. Catalog counts are instance-wide (the
// catalog is shared and read-only); usage counts are scoped to one org.
type StandardStats struct {
	StandardID       int64      `json:"standard_id"`
	Controls         int        `json:"controls"`
	ControlsWithCWE  int        `json:"controls_with_cwe"`
	DistinctCWEs     int        `json:"distinct_cwes"`
	Mappings         int        `json:"mappings"`
	OfficialMappings int        `json:"official_mappings"`
	DerivedMappings  int        `json:"derived_mappings"`
	OrgFindings      int        `json:"org_findings"`
	OrgReviews       int        `json:"org_reviews"`
	OrgControlsHit   int        `json:"org_controls_hit"`
	OrgDismissed     int        `json:"org_dismissed"`
	LastFindingAt    *time.Time `json:"last_finding_at,omitempty"`
	LatestVettedAt   *time.Time `json:"latest_vetted_at,omitempty"`
}

// InspectMapping is one CWE -> control link with its provenance.
type InspectMapping struct {
	CWE            int       `json:"cwe"`
	Basis          string    `json:"basis"`
	DerivationNote string    `json:"derivation_note,omitempty"`
	Source         string    `json:"source"`
	SourceVersion  string    `json:"source_version"`
	VettedAt       time.Time `json:"vetted_at"`
	VettedBy       string    `json:"vetted_by"`
}

// InspectControl is one control with its mapped CWEs and this org's usage.
type InspectControl struct {
	Ref       string           `json:"control_ref"`
	Title     string           `json:"title"`
	SourceURL string           `json:"source_url"`
	Findings  int              `json:"org_findings"`
	Mappings  []InspectMapping `json:"mappings"`
}

// InspectedStandard is the standard's identity and publisher.
type InspectedStandard struct {
	Standard
	Publisher string `json:"publisher"`
	SourceURL string `json:"source_url"`
}

// StandardInspection is the full stored rule set of one standard.
type StandardInspection struct {
	Standard InspectedStandard `json:"standard"`
	Stats    StandardStats     `json:"stats"`
	Controls []InspectControl  `json:"controls"`
}

// LoadStats returns stats for every active standard, keyed by standard id.
func LoadStats(ctx context.Context, db *sql.DB, orgID int64) (map[int64]StandardStats, error) {
	out := map[int64]StandardStats{}
	rows, err := db.QueryContext(ctx, `
		SELECT s.id,
		       COUNT(DISTINCT c.id),
		       COUNT(DISTINCT m.control_id),
		       COUNT(DISTINCT m.cwe_id),
		       COUNT(m.cwe_id),
		       COUNT(m.cwe_id) FILTER (WHERE m.mapping_basis = 'official'),
		       COUNT(m.cwe_id) FILTER (WHERE m.mapping_basis = 'derived'),
		       MAX(m.vetted_at)
		FROM security_standards s
		LEFT JOIN security_controls c ON c.standard_id = s.id
		LEFT JOIN security_cwe_controls m ON m.control_id = c.id
		WHERE s.is_active
		GROUP BY s.id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st StandardStats
		if err := rows.Scan(&st.StandardID, &st.Controls, &st.ControlsWithCWE, &st.DistinctCWEs,
			&st.Mappings, &st.OfficialMappings, &st.DerivedMappings, &st.LatestVettedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out[st.StandardID] = st
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	urows, err := db.QueryContext(ctx, `
		SELECT f.standard_id, COUNT(*), COUNT(DISTINCT f.review_id), COUNT(DISTINCT f.control_id), MAX(f.created_at)
		FROM review_security_findings f
		WHERE f.org_id = $1 AND f.standard_id IS NOT NULL
		GROUP BY f.standard_id`, orgID)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var id int64
		var n, reviews, controls int
		var last time.Time
		if err := urows.Scan(&id, &n, &reviews, &controls, &last); err != nil {
			return nil, err
		}
		st := out[id]
		st.OrgFindings, st.OrgReviews, st.OrgControlsHit = n, reviews, controls
		st.LastFindingAt = &last
		out[id] = st
	}
	if err := urows.Err(); err != nil {
		return nil, err
	}

	// Findings dismissed as false positive that would have counted here.
	drows, err := db.QueryContext(ctx, `
		SELECT f.standard_id, COUNT(DISTINCT (f.review_id, f.file_path, f.line_number, f.cwe_id))
		FROM review_security_findings f
		WHERE f.org_id = $1 AND f.standard_id IS NOT NULL AND EXISTS (
		  SELECT 1 FROM (
		    SELECT DISTINCT ON (review_id, file_path, line_number, cwe_id) review_id, file_path, line_number, cwe_id, status
		    FROM security_finding_triage WHERE org_id = $1
		    ORDER BY review_id, file_path, line_number, cwe_id, id DESC
		  ) t WHERE t.status = 'false_positive' AND t.review_id = f.review_id AND t.file_path = f.file_path
		        AND t.line_number = f.line_number AND t.cwe_id = f.cwe_id)
		GROUP BY f.standard_id`, orgID)
	if err != nil {
		return nil, err
	}
	defer drows.Close()
	for drows.Next() {
		var id int64
		var n int
		if err := drows.Scan(&id, &n); err != nil {
			return nil, err
		}
		st := out[id]
		st.OrgDismissed = n
		out[id] = st
	}
	return out, drows.Err()
}

// InspectStandard returns every control and CWE mapping stored for a standard.
func InspectStandard(ctx context.Context, db *sql.DB, orgID, standardID int64) (*StandardInspection, error) {
	var s InspectedStandard
	err := db.QueryRowContext(ctx, `
		SELECT id, slug, name, version, publisher, source_url, coverage
		FROM security_standards WHERE id = $1 AND is_active`, standardID).
		Scan(&s.ID, &s.Slug, &s.Name, &s.Version, &s.Publisher, &s.SourceURL, &s.Coverage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrStandardNotFound
	}
	if err != nil {
		return nil, err
	}
	stats, err := LoadStats(ctx, db, orgID)
	if err != nil {
		return nil, err
	}
	st := stats[standardID]
	st.StandardID = standardID
	insp := &StandardInspection{Standard: s, Stats: st, Controls: []InspectControl{}}

	rows, err := db.QueryContext(ctx, `
		SELECT c.id, c.control_ref, c.title, c.source_url,
		       (SELECT COUNT(*) FROM review_security_findings f WHERE f.org_id = $2 AND f.control_id = c.id)
		FROM security_controls c WHERE c.standard_id = $1 ORDER BY c.id`, standardID, orgID)
	if err != nil {
		return nil, err
	}
	byID := map[int64]int{}
	for rows.Next() {
		var id int64
		var c InspectControl
		if err := rows.Scan(&id, &c.Ref, &c.Title, &c.SourceURL, &c.Findings); err != nil {
			rows.Close()
			return nil, err
		}
		c.Title = CleanTitle(c.Title)
		c.Mappings = []InspectMapping{}
		byID[id] = len(insp.Controls)
		insp.Controls = append(insp.Controls, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	mrows, err := db.QueryContext(ctx, `
		SELECT m.control_id, m.cwe_id, m.mapping_basis, m.derivation_note, m.mapping_source, m.mapping_version, m.vetted_at, m.vetted_by
		FROM security_cwe_controls m JOIN security_controls c ON c.id = m.control_id
		WHERE c.standard_id = $1 ORDER BY m.control_id, m.cwe_id`, standardID)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var cid int64
		var m InspectMapping
		if err := mrows.Scan(&cid, &m.CWE, &m.Basis, &m.DerivationNote, &m.Source, &m.SourceVersion, &m.VettedAt, &m.VettedBy); err != nil {
			return nil, err
		}
		if i, ok := byID[cid]; ok {
			insp.Controls[i].Mappings = append(insp.Controls[i].Mappings, m)
		}
	}
	return insp, mrows.Err()
}
