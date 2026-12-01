package blastradius

import (
	"fmt"
	"math"
	"strings"
)

// SentrySignalName is the Signal.Name real production-error evidence from the
// Sentry integration is recorded under (see internal/sentryintegration),
// matching the generic convention CrossRepoSignalName already established -
// the frontend's allSignals()/Math Mode breakdown need no special case for
// it, they already render any named, categorized, pointed Signal.
const SentrySignalName = "Production errors (Sentry)"

// sentryErrorWeight/sentryBlastRadiusWeight/sentryMaxBonus keep a file's
// Sentry history from dominating a hunk's score the way a single new static
// signal could: log1p'd inputs mean even a file with thousands of recorded
// errors or an enormous blast radius saturates smoothly rather than
// producing an arbitrarily large number, and the hard cap below matches the
// same order of magnitude as crossRepoMaxBonus/FileCouplingBonus so this one
// new input can nudge a hunk's rank, never single-handedly flip its tier.
const (
	sentryErrorWeight       = 3.0
	sentryBlastRadiusWeight = 2.0
	sentryMaxBonus          = 20.0
)

// SentryBonus computes the bounded, normalized Points contribution for one
// file's aggregated Sentry history (errorCount: summed error_count across
// that file's sentry_file_signals rows; blastRadiusVal: the max blast_radius
// among them - the same aggregation riskscore.LoadSentrySignals already uses
// for the ML risk model, so both scoring paths treat the same data the same
// way). Returns 0 when there is nothing to add (errorCount <= 0), so callers
// can skip recording a zero-value signal.
func SentryBonus(errorCount int, blastRadiusVal float64) float64 {
	if errorCount <= 0 {
		return 0
	}
	raw := sentryErrorWeight*math.Log1p(float64(errorCount)) + sentryBlastRadiusWeight*math.Log1p(math.Max(0, blastRadiusVal))
	return math.Min(raw, sentryMaxBonus)
}

// RecordSentrySignal attaches a capped "architecture"-category Signal
// carrying one sentry_file_signals row's production-error evidence to
// filePath's matching hunk, and returns whether it found one. It prefers
// attaching to the touched symbol named functionName when report's AST
// analysis found one ANYWHERE in that file (so Math Mode's per-symbol
// step-by-step breakdown shows it by name in both the linear and sqrt
// roll-up modes - a hunk-level Signal is only individually itemized in
// linear mode) - and scopes the bonus to that one hunk only, never to a
// sibling hunk in the same file that doesn't touch that function. Only when
// no symbol anywhere in the file matches functionName (including when
// functionName is empty - Sentry had no culprit function for this file) does
// it fall back to a hunk-level Signal, applied to every hunk of the file,
// since the evidence is still real but file-scoped, not hunk-scoped.
// Idempotent: a re-run (e.g. the next sync pulling a higher error count)
// replaces its own prior signal and Raw contribution instead of stacking a
// second one, exactly like RecordCrossRepoImpact. The caller must call
// Renormalize on the whole report afterward (not here, so a batch of files
// only renormalizes once).
func RecordSentrySignal(report *Report, filePath, functionName string, errorCount int, blastRadiusVal float64, issueURL string) bool {
	bonus := SentryBonus(errorCount, blastRadiusVal)
	if bonus <= 0 {
		return false
	}
	detail := sentryDetail(functionName, errorCount, blastRadiusVal, issueURL)

	for fi := range report.Files {
		file := &report.Files[fi]
		if file.Path != filePath {
			continue
		}

		var targetHunk *HunkReport
		var targetSym *SymbolContribution
		if functionName != "" {
		findSymbol:
			for hi := range file.Hunks {
				hunk := &file.Hunks[hi]
				for si := range hunk.Symbols {
					sym := &hunk.Symbols[si]
					if strings.EqualFold(sym.Name, functionName) || strings.EqualFold(shortName(sym.QualifiedName), functionName) {
						targetHunk, targetSym = hunk, sym
						break findSymbol
					}
				}
			}
		}

		if targetSym != nil {
			if prior := removeSignalByName(targetSym, SentrySignalName); prior != 0 {
				targetSym.BlastRadiusRaw -= prior
				targetHunk.BlastRadiusRaw -= prior
			}
			targetSym.Signals = append(targetSym.Signals, Signal{Name: SentrySignalName, Detail: detail, Points: bonus, Category: "architecture"})
			targetSym.BlastRadiusRaw += bonus
			targetHunk.BlastRadiusRaw += bonus
			return true
		}

		// No matching symbol anywhere in the file: file-level evidence with
		// no identifiable function, applied to every hunk of the file.
		changed := false
		for hi := range file.Hunks {
			hunk := &file.Hunks[hi]
			if prior := removeHunkSignalByName(hunk, SentrySignalName); prior != 0 {
				hunk.BlastRadiusRaw -= prior
			}
			hunk.Signals = append(hunk.Signals, Signal{Name: SentrySignalName, Detail: detail, Points: bonus, Category: "architecture"})
			hunk.BlastRadiusRaw += bonus
			changed = true
		}
		return changed
	}
	return false
}

// removeHunkSignalByName is removeSignalByName generalized to a HunkReport's
// own top-level Signals (the fallback path in RecordSentrySignal, when no
// touched symbol matches functionName).
func removeHunkSignalByName(hunk *HunkReport, name string) float64 {
	var prior float64
	kept := hunk.Signals[:0]
	for _, s := range hunk.Signals {
		if s.Name == name {
			prior += s.Points
			continue
		}
		kept = append(kept, s)
	}
	hunk.Signals = kept
	return prior
}

// sentryDetail keeps the inline summary short and jargon-free: "blast
// radius" here would mean Sentry's own distinct-users-affected metric, which
// reads as a duplicate/contradiction of this page's own "Blast Radius"
// score, so it's spelled out in plain words instead. The issue URL is left
// as a bare trailing token (not prose) so the frontend can cleanly swap it
// for a clickable "View in Sentry" link rather than printing the raw URL.
func sentryDetail(functionName string, errorCount int, blastRadiusVal float64, issueURL string) string {
	who := functionName
	if who == "" {
		who = "this file"
	}
	plural := "s"
	if errorCount == 1 {
		plural = ""
	}
	base := fmt.Sprintf("%d production error%s for %s", errorCount, plural, who)
	if blastRadiusVal >= 1 {
		base += fmt.Sprintf(" (~%.0f users affected)", blastRadiusVal)
	}
	if issueURL != "" {
		base += " " + issueURL
	}
	return base
}
