package securitystandards

import "regexp"

var (
	mdLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	cheatRef = regexp.MustCompile(`\s*\(\[?C\d+[^)]*\)`)
)

// CleanTitle turns a control title from a publisher's source data into plain
// text. ASVS requirement text carries markdown links and "([C3, C4](url))"
// cheat-sheet cross references; neither belongs in a certificate or a table cell.
func CleanTitle(s string) string {
	s = mdLink.ReplaceAllString(s, "$1")
	return cheatRef.ReplaceAllString(s, "")
}
