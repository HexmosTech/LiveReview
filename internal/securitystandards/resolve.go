// Package securitystandards resolves which security standards (OWASP, PCI DSS,
// ISO 27001, ...) are enabled for a review, and maps CWE-tagged findings onto
// the controls of those standards.
//
// Resolution is layered, most specific wins:
//
//	repository override (enabled|disabled)  >  org toggle  >  instance default
//
// A repository row with mode "inherit" (or no row at all) defers to the org
// layer; a missing org row defers to the instance default; no instance default
// means the standard is off.
package securitystandards

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
)

// Repo override modes.
const (
	ModeInherit  = "inherit"
	ModeEnabled  = "enabled"
	ModeDisabled = "disabled"
)

// Sources describing which layer decided a standard's effective state.
const (
	SourceRepo     = "repo"
	SourceOrg      = "org"
	SourceInstance = "instance"
	SourceNone     = "none"
)

// DefaultSettingsRowName is the system_settings row holding the instance default.
const DefaultSettingsRowName = "security_standards_default"

// Standard is one catalog entry.
type Standard struct {
	ID       int64  `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Coverage string `json:"coverage"`
}

// Effective is the resolved state of one standard for an (org, repo).
type Effective struct {
	Standard Standard `json:"standard"`
	Enabled  bool     `json:"enabled"`
	Source   string   `json:"source"` // which layer decided: repo|org|instance|none
}

// InstanceDefault is the JSON stored in system_settings.
type InstanceDefault struct {
	EnabledSlugs []string `json:"enabled_slugs"`
}

// layers is the raw input to resolve; kept separate from the DB so the
// precedence logic is unit-testable.
type layers struct {
	standards []Standard
	instance  map[string]bool  // slug -> enabled (absent = no default)
	org       map[int64]bool   // standard id -> enabled (absent = no row)
	repo      map[int64]string // standard id -> mode (absent = no row)
}

func resolve(l layers) []Effective {
	out := make([]Effective, 0, len(l.standards))
	for _, s := range l.standards {
		e := Effective{Standard: s, Source: SourceNone}
		if on, ok := l.instance[s.Slug]; ok {
			e.Enabled, e.Source = on, SourceInstance
		}
		if on, ok := l.org[s.ID]; ok {
			e.Enabled, e.Source = on, SourceOrg
		}
		switch l.repo[s.ID] {
		case ModeEnabled:
			e.Enabled, e.Source = true, SourceRepo
		case ModeDisabled:
			e.Enabled, e.Source = false, SourceRepo
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Standard.ID < out[j].Standard.ID })
	return out
}

// ResolveEffective returns the effective state of every active standard for
// orgID and (optionally) repositoryID. repositoryID 0 means "no repo scope".
// The caller must have already verified that repositoryID belongs to orgID;
// the repo layer is additionally filtered by org_id here as a guardrail.
func ResolveEffective(ctx context.Context, db *sql.DB, orgID, repositoryID int64) ([]Effective, error) {
	l := layers{
		instance: map[string]bool{},
		org:      map[int64]bool{},
		repo:     map[int64]string{},
	}

	rows, err := db.QueryContext(ctx, `
		SELECT id, slug, name, version, coverage
		FROM security_standards WHERE is_active ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s Standard
		if err := rows.Scan(&s.ID, &s.Slug, &s.Name, &s.Version, &s.Coverage); err != nil {
			rows.Close()
			return nil, err
		}
		l.standards = append(l.standards, s)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	var raw []byte
	err = db.QueryRowContext(ctx, `SELECT data FROM system_settings WHERE name = $1`, DefaultSettingsRowName).Scan(&raw)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == nil {
		var def InstanceDefault
		if jerr := json.Unmarshal(raw, &def); jerr != nil {
			return nil, jerr
		}
		for _, slug := range def.EnabledSlugs {
			l.instance[slug] = true
		}
		// Slugs absent from the list are explicitly off under a configured default.
		for _, s := range l.standards {
			if _, ok := l.instance[s.Slug]; !ok {
				l.instance[s.Slug] = false
			}
		}
	}

	orgRows, err := db.QueryContext(ctx,
		`SELECT standard_id, enabled FROM org_security_standards WHERE org_id = $1`, orgID)
	if err != nil {
		return nil, err
	}
	for orgRows.Next() {
		var id int64
		var on bool
		if err := orgRows.Scan(&id, &on); err != nil {
			orgRows.Close()
			return nil, err
		}
		l.org[id] = on
	}
	if err := orgRows.Close(); err != nil {
		return nil, err
	}

	if repositoryID > 0 {
		repoRows, err := db.QueryContext(ctx, `
			SELECT standard_id, mode FROM repo_security_standards
			WHERE org_id = $1 AND repository_id = $2`, orgID, repositoryID)
		if err != nil {
			return nil, err
		}
		for repoRows.Next() {
			var id int64
			var mode string
			if err := repoRows.Scan(&id, &mode); err != nil {
				repoRows.Close()
				return nil, err
			}
			l.repo[id] = mode
		}
		if err := repoRows.Close(); err != nil {
			return nil, err
		}
	}

	return resolve(l), nil
}

// EnabledOnly filters ResolveEffective output down to enabled standards.
func EnabledOnly(all []Effective) []Standard {
	var out []Standard
	for _, e := range all {
		if e.Enabled {
			out = append(out, e.Standard)
		}
	}
	return out
}
