package jobqueue

import (
	"strings"
	"testing"
)

func TestTrimSetupError(t *testing.T) {
	if got := trimSetupError("  failed: 403\nstack line\n"); got != "failed: 403" {
		t.Fatalf("got %q, want the first line only", got)
	}
	long := strings.Repeat("x", 500)
	if got := trimSetupError(long); len(got) > 310 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long error not capped: %d chars", len(got))
	}
}
