package blastradius

import (
	"fmt"
	"math"
)

// DatadogSignalName is the Signal.Name file-attributable Datadog production
// evidence is recorded under. Only correlation_level='file' rows ever reach
// here (see internal/policyengine/engine.go's enrichBlastRadiusWithDatadog);
// service- and dependency-scoped evidence never enriches a specific hunk.
const DatadogSignalName = "Production errors (Datadog)"

const (
	datadogErrorWeight   = 3.0
	datadogMaxBonus      = 20.0
	datadogLatencyWeight = 2.0
)

// countBasedDatadogSignalTypes are scored by how often they happened; the
// remaining file-attributable type (p95 latency) is scored by value.
var countBasedDatadogSignalTypes = map[string]bool{
	"datadog_error_count": true,
}

// DatadogBonus computes the bounded Points contribution for one
// file-attributable datadog_signals row.
func DatadogBonus(signalType string, eventCount int, value float64) float64 {
	if countBasedDatadogSignalTypes[signalType] {
		if eventCount <= 0 {
			return 0
		}
		return math.Min(datadogErrorWeight*math.Log1p(float64(eventCount)), datadogMaxBonus)
	}
	switch signalType {
	case "datadog_p95_latency_ms":
		if value <= 0 {
			return 0
		}
		return math.Min(datadogLatencyWeight*math.Log1p(value), datadogMaxBonus)
	default:
		return 0
	}
}

// RecordDatadogSignal attaches a capped "architecture"-category Signal
// carrying one file-attributable datadog_signals row's evidence to
// filePath's matching hunk/symbol, same convention as RecordNewRelicSignal.
// Idempotent per (filePath, signalType). Caller must Renormalize.
func RecordDatadogSignal(report *Report, filePath, functionName, signalType string, eventCount int, value float64, detailURL string) bool {
	bonus := DatadogBonus(signalType, eventCount, value)
	if bonus <= 0 {
		return false
	}
	signalName := fmt.Sprintf("%s (%s)", DatadogSignalName, signalType)
	detail := datadogDetail(functionName, signalType, eventCount, value, detailURL)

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

func datadogDetail(functionName, signalType string, eventCount int, value float64, detailURL string) string {
	who := functionName
	if who == "" {
		who = "this file"
	}
	var base string
	switch signalType {
	case "datadog_p95_latency_ms":
		base = fmt.Sprintf("p95 latency %.0fms for %s (Datadog)", value, who)
	default:
		plural := "s"
		if eventCount == 1 {
			plural = ""
		}
		base = fmt.Sprintf("%d production error%s for %s (Datadog)", eventCount, plural, who)
	}
	if detailURL != "" {
		base += " " + detailURL
	}
	return base
}
