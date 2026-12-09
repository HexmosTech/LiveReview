package securitystandards

import (
	"context"
	"database/sql"
	"sort"

	"github.com/lib/pq"
)

// ControlRef is one standard control a CWE maps onto.
type ControlRef struct {
	StandardID   int64  `json:"standard_id"`
	StandardSlug string `json:"standard_slug"`
	StandardName string `json:"standard_name"`
	ControlID    int64  `json:"control_id"`
	ControlRef   string `json:"control_ref"`
	Title        string `json:"title"`
	SourceURL    string `json:"source_url"`
}

// MapCWE returns the controls that cweID maps to, restricted to the enabled
// standards. An unknown CWE, or one with no mapping in an enabled standard,
// returns no controls: the finding stays generic and makes no standards claim.
func MapCWE(ctx context.Context, db *sql.DB, cweID int, enabled []Standard) ([]ControlRef, error) {
	if cweID <= 0 || len(enabled) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(enabled))
	for _, s := range enabled {
		ids = append(ids, s.ID)
	}
	rows, err := db.QueryContext(ctx, `
		SELECT st.id, st.slug, st.name, c.id, c.control_ref, c.title, c.source_url
		FROM security_cwe_controls m
		JOIN security_controls c ON c.id = m.control_id
		JOIN security_standards st ON st.id = c.standard_id
		WHERE m.cwe_id = $1 AND st.is_active AND st.id = ANY($2)
		ORDER BY st.id, c.control_ref`, cweID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ControlRef
	for rows.Next() {
		var r ControlRef
		if err := rows.Scan(&r.StandardID, &r.StandardSlug, &r.StandardName,
			&r.ControlID, &r.ControlRef, &r.Title, &r.SourceURL); err != nil {
			return nil, err
		}
		r.Title = CleanTitle(r.Title)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StandardID < out[j].StandardID })
	return out, nil
}
