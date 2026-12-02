package blastradius

import (
	"fmt"
	"math"
)

// NewRelicSignalName is the Signal.Name file-attributable New Relic
// production evidence is recorded under (error groups, span errors,
// browser/mobile crashes, log errors - see the New Relic integration
// plan's mapping section), matching the generic Signal convention
// SentrySignalName/CrossRepoSignalName already established.
const NewRelicSignalName = "Production errors (New Relic)"

// newrelicErrorWeight/newrelicMaxBonus mirror sentryErrorWeight/
// sentryMaxBonus's reasoning exactly: log1p compresses an unbounded
// error/event count so one file's history can't dominate a hunk's
// score, and the hard cap keeps this one new input in the same order of
// magnitude as crossRepoMaxBonus/sentryMaxBonus - a nudge, never a
// single-handed tier flip.
const (
	newrelicErrorWeight = 3.0
	newrelicMaxBonus    = 20.0
)

// newrelicApdexWeight/newrelicLatencyWeight scale the two metric-type
// (as opposed to count-type) file-attributable signals, which have no
// event_count at all - apdex_deficit is already a 0..1 severity score,
// so it scales linearly; p95_latency_ms is log-compressed the same way
// an error count is, since latency is unbounded above. Both share
// newrelicMaxBonus as their cap, same "nudge, never a tier flip" ceiling.
const (
	newrelicApdexWeight   = newrelicMaxBonus // deficit=1.0 (fully unhealthy) hits the cap exactly
	newrelicLatencyWeight = 2.0
)

// countBasedNewRelicSignalTypes are the signal types whose severity is
// "how many times did this happen" (an error, a crash, a log line) - the
// rest that reach RecordNewRelicSignal (apdex_deficit, p95_latency_ms,
// db_query_time_ms) are "how bad is this metric", scored by value instead.
var countBasedNewRelicSignalTypes = map[string]bool{
	"error_group_count":     true,
	"browser_js_error_rate": true,
	"mobile_crash_rate":     true,
	"span_error_rate":       true,
	"log_error_count":       true,
}

// NewRelicBonus computes the bounded Points contribution for one
// file-attributable newrelic_signals row. Count-type signals (errors,
// crashes) are weighted by eventCount; metric-type signals (apdex
// deficit, p95 latency) have no meaningful event_count and are instead
// weighted by value, scaled per signalType. Returns 0 when there's
// nothing to add, so callers can skip recording a zero-value signal.
func NewRelicBonus(signalType string, eventCount int, value float64) float64 {
	if countBasedNewRelicSignalTypes[signalType] {
		if eventCount <= 0 {
			return 0
		}
		return math.Min(newrelicErrorWeight*math.Log1p(float64(eventCount)), newrelicMaxBonus)
	}
	switch signalType {
	case "apdex_deficit":
		if value <= 0 {
			return 0
		}
		return math.Min(newrelicApdexWeight*value, newrelicMaxBonus)
	case "p95_latency_ms", "db_query_time_ms":
		if value <= 0 {
			return 0
		}
		return math.Min(newrelicLatencyWeight*math.Log1p(value), newrelicMaxBonus)
	default:
		return 0
	}
}

// RecordNewRelicSignal attaches a capped "architecture"-category Signal
// carrying one file-attributable newrelic_signals row's evidence to
// filePath's matching hunk/symbol, same convention as
// RecordSentrySignal: prefers the touched symbol named functionName
// wherever it's found in the file (via the shared findMatchingSymbol
// helper), falling back to every hunk of the file when no symbol
// matches (including when functionName is empty - an entity-scoped or
// unparsed signal). Idempotent per (filePath, signalType): a re-run
// replaces its own prior signal/contribution rather than stacking.
// Caller must call Renormalize on the whole report afterward.
func RecordNewRelicSignal(report *Report, filePath, functionName, signalType string, eventCount int, value float64, detailURL string) bool {
	bonus := NewRelicBonus(signalType, eventCount, value)
	if bonus <= 0 {
		return false
	}
	signalName := fmt.Sprintf("%s (%s)", NewRelicSignalName, signalType)
	detail := newrelicDetail(functionName, signalType, eventCount, value, detailURL)

	for fi := range report.Files {
		file := &report.Files[fi]
		if file.Path != filePath {
			continue
		}

		targetHunk, targetSym, found := findMatchingSymbol(file, functionName)
		if found {
			if prior := removeSignalByName(targetSym, signalName); prior != 0 {
				targetSym.BlastRadiusRaw -= prior
				targetHunk.BlastRadiusRaw -= prior
			}
			targetSym.Signals = append(targetSym.Signals, Signal{Name: signalName, Detail: detail, Points: bonus, Category: "architecture"})
			targetSym.BlastRadiusRaw += bonus
			targetHunk.BlastRadiusRaw += bonus
			return true
		}

		changed := false
		for hi := range file.Hunks {
			hunk := &file.Hunks[hi]
			if prior := removeHunkSignalByName(hunk, signalName); prior != 0 {
				hunk.BlastRadiusRaw -= prior
			}
			hunk.Signals = append(hunk.Signals, Signal{Name: signalName, Detail: detail, Points: bonus, Category: "architecture"})
			hunk.BlastRadiusRaw += bonus
			changed = true
		}
		return changed
	}
	return false
}

// newrelicDetail mirrors sentryDetail's plain-words posture: spells out
// what kind of New Relic signal this is (error group, span error,
// browser/mobile crash, log error) rather than a raw signal_type token,
// and leaves detailURL as a bare trailing token the frontend can swap
// for a clickable "View in New Relic" link.
func newrelicDetail(functionName, signalType string, eventCount int, value float64, detailURL string) string {
	who := functionName
	if who == "" {
		who = "this file"
	}
	var base string
	switch signalType {
	case "apdex_deficit":
		base = fmt.Sprintf("Apdex deficit %.0f%% for %s", value*100, who)
	case "p95_latency_ms":
		base = fmt.Sprintf("p95 latency %.0fms for %s", value, who)
	case "db_query_time_ms":
		base = fmt.Sprintf("DB query time %.0fms for %s", value, who)
	default:
		plural := "s"
		if eventCount == 1 {
			plural = ""
		}
		kind := humanSignalType(signalType)
		base = fmt.Sprintf("%d %s%s for %s", eventCount, kind, plural, who)
	}
	if detailURL != "" {
		base += " " + detailURL
	}
	return base
}

func humanSignalType(signalType string) string {
	switch signalType {
	case "error_group_count":
		return "production error"
	case "browser_js_error_rate":
		return "browser JS error"
	case "mobile_crash_rate":
		return "mobile crash"
	case "span_error_rate":
		return "span error"
	case "log_error_count":
		return "error-level log"
	default:
		return "production event"
	}
}
