package blastradius

import "testing"

func TestSentryBonus_ZeroWhenNoErrors(t *testing.T) {
	if got := SentryBonus(0, 10); got != 0 {
		t.Fatalf("SentryBonus(0, 10) = %v, want 0", got)
	}
}

func TestSentryBonus_LogScaledAndCapped(t *testing.T) {
	small := SentryBonus(1, 0)
	large := SentryBonus(10_000, 10_000)
	if small <= 0 {
		t.Fatalf("SentryBonus(1, 0) = %v, want > 0", small)
	}
	if large > sentryMaxBonus {
		t.Fatalf("SentryBonus(10000, 10000) = %v, want <= cap %v", large, sentryMaxBonus)
	}
	if large <= small {
		t.Fatalf("a much larger error/blast-radius input should score higher: small=%v large=%v", small, large)
	}
}

func TestRecordSentrySignal_NoMatch(t *testing.T) {
	r := loadTestReport(t)
	ok := RecordSentrySignal(&r, "no/such/file.go", "NoSuchFunc", 4, 2, "")
	if ok {
		t.Fatal("expected no match for a nonexistent file")
	}
}

func TestRecordSentrySignal_ZeroErrorsIsNoop(t *testing.T) {
	r := loadTestReport(t)
	before := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	ok := RecordSentrySignal(&r, crossRepoTestFile, "ChatConversation", 0, 0, "")
	if ok {
		t.Fatal("expected false when errorCount is 0 (nothing to add)")
	}
	after := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	if after.BlastRadiusRaw != before.BlastRadiusRaw {
		t.Fatal("zero-error input must not change the hunk")
	}
}

// TestRecordSentrySignal_AttachesToMatchingSymbol asserts that when the
// Sentry function name matches a symbol the AST found in this hunk, the
// signal is attached to that symbol (not the hunk) so Math Mode's per-symbol
// step-by-step breakdown itemizes it by name in both roll-up modes.
func TestRecordSentrySignal_AttachesToMatchingSymbol(t *testing.T) {
	r := loadTestReport(t)
	before := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)

	wantBonus := SentryBonus(4, 2)
	if !RecordSentrySignal(&r, crossRepoTestFile, "ChatConversation", 4, 2, "https://example.sentry.io/issues/1/") {
		t.Fatal("expected a match")
	}

	after := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	wantRaw := before.BlastRadiusRaw + wantBonus
	if after.BlastRadiusRaw != wantRaw {
		t.Fatalf("BlastRadiusRaw = %v, want %v", after.BlastRadiusRaw, wantRaw)
	}

	var sym *SymbolContribution
	for i := range after.Symbols {
		if after.Symbols[i].QualifiedName == crossRepoTestSymbol {
			sym = &after.Symbols[i]
		}
	}
	if sym == nil {
		t.Fatal("symbol not found after RecordSentrySignal")
	}
	found := false
	for _, s := range sym.Signals {
		if s.Name == SentrySignalName && s.Category == "architecture" {
			found = true
			if s.Points != wantBonus {
				t.Fatalf("signal Points = %v, want %v", s.Points, wantBonus)
			}
		}
	}
	if !found {
		t.Fatal("expected a Production errors (Sentry) signal with Category=architecture on the matched symbol")
	}
	for _, hs := range after.Signals {
		if hs.Name == SentrySignalName {
			t.Fatal("signal should be attached to the matching symbol, not duplicated at hunk level")
		}
	}
}

// TestRecordSentrySignal_FallsBackToHunkLevel asserts that when no touched
// symbol's name matches, the evidence is still recorded (as a hunk-level
// Signal) rather than silently dropped.
func TestRecordSentrySignal_FallsBackToHunkLevel(t *testing.T) {
	r := loadTestReport(t)
	before := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	wantBonus := SentryBonus(3, 0)

	if !RecordSentrySignal(&r, crossRepoTestFile, "someUnrelatedHelper", 3, 0, "") {
		t.Fatal("expected a file-level match even with no matching symbol")
	}

	after := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)
	if after.BlastRadiusRaw != before.BlastRadiusRaw+wantBonus {
		t.Fatalf("BlastRadiusRaw = %v, want %v", after.BlastRadiusRaw, before.BlastRadiusRaw+wantBonus)
	}
	found := false
	for _, s := range after.Signals {
		if s.Name == SentrySignalName && s.Category == "architecture" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected a hunk-level Production errors (Sentry) signal")
	}
}

// TestRecordSentrySignal_DoesNotLeakToSiblingHunk guards against the bug an
// earlier version of RecordSentrySignal had: applying a function-scoped
// bonus to every hunk in the file (even ones that don't contain the matched
// symbol) instead of only the one hunk that does. crossRepoTestFile has a
// second hunk (NewStart 913) that ALSO happens to contain a symbol named
// "ChatConversation" - RecordSentrySignal breaks on the first match (hunk
// 841) and must leave the second hunk's score untouched, not double-apply
// or otherwise touch it.
func TestRecordSentrySignal_DoesNotLeakToSiblingHunk(t *testing.T) {
	r := loadTestReport(t)
	const siblingHunkStart = 913
	before := findHunk(t, r, crossRepoTestFile, siblingHunkStart)

	if !RecordSentrySignal(&r, crossRepoTestFile, "ChatConversation", 4, 2, "") {
		t.Fatal("expected a match")
	}

	after := findHunk(t, r, crossRepoTestFile, siblingHunkStart)
	if after.BlastRadiusRaw != before.BlastRadiusRaw {
		t.Fatalf("sibling hunk BlastRadiusRaw changed: before=%v after=%v", before.BlastRadiusRaw, after.BlastRadiusRaw)
	}
	for _, s := range after.Signals {
		if s.Name == SentrySignalName {
			t.Fatal("sibling hunk should not have received a hunk-level Sentry signal")
		}
	}
}

// TestRecordSentrySignal_IsIdempotent guards against a re-sync (e.g. the next
// hourly pull with an updated error count) stacking a second bonus on top of
// the first instead of replacing it.
func TestRecordSentrySignal_IsIdempotent(t *testing.T) {
	r := loadTestReport(t)
	before := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)

	RecordSentrySignal(&r, crossRepoTestFile, "ChatConversation", 4, 2, "")
	afterFirst := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)

	RecordSentrySignal(&r, crossRepoTestFile, "ChatConversation", 9, 6, "")
	afterSecond := findHunk(t, r, crossRepoTestFile, crossRepoTestStart)

	wantSecondBonus := SentryBonus(9, 6)
	if afterSecond.BlastRadiusRaw != before.BlastRadiusRaw+wantSecondBonus {
		t.Fatalf("second call should replace, not stack: before=%v afterFirst=%v afterSecond=%v wantSecondBonus=%v",
			before.BlastRadiusRaw, afterFirst.BlastRadiusRaw, afterSecond.BlastRadiusRaw, wantSecondBonus)
	}
}
