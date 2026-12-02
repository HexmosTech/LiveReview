package blastradius

import "strings"

// findMatchingSymbol searches every hunk of file for a touched symbol named
// functionName (matched against either its short Name or the short form of
// its QualifiedName, case-insensitively), returning the first match found
// anywhere in the file - not just within one hunk - so evidence attributed
// by name (a Sentry culprit function, a New Relic transaction name) lands on
// the right hunk even when the diff's hunk boundaries don't line up with
// where the tool-reported function happens to sit. Returns (nil, nil, false)
// when functionName is empty or no symbol matches, in which case callers
// fall back to file-level, every-hunk evidence (see RecordSentrySignal/
// RecordNewRelicSignal). Factored out of RecordSentrySignal so both Sentry's
// and New Relic's production-signals integrations share one matching rule
// rather than drifting apart.
func findMatchingSymbol(file *FileReport, functionName string) (*HunkReport, *SymbolContribution, bool) {
	if functionName == "" {
		return nil, nil, false
	}
	for hi := range file.Hunks {
		hunk := &file.Hunks[hi]
		for si := range hunk.Symbols {
			sym := &hunk.Symbols[si]
			if strings.EqualFold(sym.Name, functionName) || strings.EqualFold(shortName(sym.QualifiedName), functionName) {
				return hunk, sym, true
			}
		}
	}
	return nil, nil, false
}
