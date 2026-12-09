package models

import (
	"encoding/json"
	"regexp"
	"strconv"
)

// SecurityRef is one standard control a finding's CWE maps onto. It is derived
// server-side from the model-reported CWE; the model never supplies controls.
type SecurityRef struct {
	CWE          int    `json:"cwe"` // the finding CWE that produced this ref
	StandardID   int64  `json:"standard_id"`
	StandardSlug string `json:"standard_slug"`
	StandardName string `json:"standard_name"`
	Version      string `json:"version"`
	ControlID    int64  `json:"control_id"`
	ControlRef   string `json:"control_ref"`
	Title        string `json:"title"`
	SourceURL    string `json:"source_url"`
	Basis        string `json:"basis"` // "official" | "derived"
}

// SecurityStandardInfo names an enabled standard for prompt assembly.
type SecurityStandardInfo struct {
	ID      int64
	Slug    string
	Name    string
	Version string
}

// SecurityContext carries the enabled security standards for one review and a
// CWE->controls resolver. It is built by the caller (which has DB access) so
// the review service itself stays database-free.
type SecurityContext struct {
	Standards []SecurityStandardInfo
	// MapCWE returns the controls the CWE maps to within the enabled standards.
	MapCWE func(cwe int) []SecurityRef
}

// CWEList parses the model's "cwe" field, which models emit inconsistently:
// "CWE-89", 89, "89", or an array of those. Unparseable values are dropped.
type CWEList []int

var cweDigits = regexp.MustCompile(`^\s*(?i:cwe)?[-: ]*(\d{1,5})\s*$`)

func parseCWE(raw json.RawMessage) []int {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if m := cweDigits.FindStringSubmatch(s); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n > 0 {
				return []int{n}
			}
		}
		return nil
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		if n > 0 {
			return []int{n}
		}
		return nil
	}
	return nil
}

func (l *CWEList) UnmarshalJSON(b []byte) error {
	*l = nil
	var arr []json.RawMessage
	if json.Unmarshal(b, &arr) == nil {
		for _, r := range arr {
			*l = append(*l, parseCWE(r)...)
		}
		return nil
	}
	*l = parseCWE(b)
	return nil
}
