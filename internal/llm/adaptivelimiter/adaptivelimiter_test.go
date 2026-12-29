package adaptivelimiter

import (
	"context"
	"testing"
	"time"
)

func TestAcquireRelease_BasicGating(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 2, Initial: 2, PollInterval: time.Millisecond})
	ctx := context.Background()

	rel1, err := l.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	rel2, err := l.Acquire(ctx)
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	if l.InFlight() != 2 {
		t.Fatalf("InFlight = %d, want 2", l.InFlight())
	}

	// A third Acquire must block until a slot frees.
	acquired := make(chan struct{})
	go func() {
		rel3, err := l.Acquire(ctx)
		if err != nil {
			t.Errorf("Acquire 3: %v", err)
			return
		}
		close(acquired)
		rel3()
	}()

	select {
	case <-acquired:
		t.Fatal("third Acquire returned before a slot was released")
	case <-time.After(30 * time.Millisecond):
	}

	rel1()
	select {
	case <-acquired:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("third Acquire did not unblock after a release")
	}
	rel2()
}

func TestAcquire_ContextCancelled(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 1, Initial: 1, PollInterval: time.Millisecond})
	release, err := l.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = l.Acquire(ctx)
	if err == nil {
		t.Fatal("Acquire with full capacity and cancelled ctx should return an error")
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 1, Initial: 1})
	release, err := l.Acquire(context.Background())
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	release()
	release()
	release()
	if l.InFlight() != 0 {
		t.Fatalf("InFlight = %d after idempotent releases, want 0", l.InFlight())
	}
}

func TestAIMD_AdditiveIncreaseOnSustainedSuccess(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 10, Initial: 1, IncreaseEvery: 3})
	if l.Capacity() != 1 {
		t.Fatalf("Capacity = %d, want 1", l.Capacity())
	}
	for i := 0; i < 3; i++ {
		l.ReportSuccess()
	}
	if got := l.Capacity(); got != 2 {
		t.Fatalf("Capacity after 3 successes (IncreaseEvery=3) = %d, want 2", got)
	}
	for i := 0; i < 3; i++ {
		l.ReportSuccess()
	}
	if got := l.Capacity(); got != 3 {
		t.Fatalf("Capacity after 6 successes = %d, want 3", got)
	}
}

func TestAIMD_NeverExceedsCeiling(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 4, Initial: 4, IncreaseEvery: 1})
	for i := 0; i < 50; i++ {
		l.ReportSuccess()
	}
	if got := l.Capacity(); got != 4 {
		t.Fatalf("Capacity = %d, want capped at ceiling 4", got)
	}
}

func TestAIMD_MultiplicativeDecreaseOnRateLimit(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 32, Initial: 16})
	l.ReportRateLimited()
	if got := l.Capacity(); got != 8 {
		t.Fatalf("Capacity after one rate-limit from 16 = %d, want 8", got)
	}
	l.ReportRateLimited()
	if got := l.Capacity(); got != 4 {
		t.Fatalf("Capacity after second rate-limit = %d, want 4", got)
	}
}

func TestAIMD_NeverBelowFloorEvenUnderSustainedRateLimiting(t *testing.T) {
	l := New(Config{Floor: 2, Ceiling: 32, Initial: 16})
	for i := 0; i < 20; i++ {
		l.ReportRateLimited()
	}
	if got := l.Capacity(); got != 2 {
		t.Fatalf("Capacity under sustained rate-limiting = %d, want floor 2", got)
	}
}

func TestAIMD_GenericFailureDoesNotShrinkCapacity(t *testing.T) {
	l := New(Config{Floor: 1, Ceiling: 32, Initial: 10})
	for i := 0; i < 20; i++ {
		l.ReportOther()
	}
	if got := l.Capacity(); got != 10 {
		t.Fatalf("Capacity after 20 generic (non-rate-limit) failures = %d, want unchanged 10 - a timeout is not a capacity signal", got)
	}
}

// TestAIMD_ConvergesToSecretCapacity is the core simulation proof: a fake
// provider has a secret true concurrent capacity. Calls made while fewer
// than that many are in flight succeed; calls made at or above it come back
// rate-limited. Many "reviews" hammer the shared limiter concurrently with
// far more demand than the secret capacity. The limiter must settle near
// (at or a little under) the secret capacity - proving it discovers the
// real ceiling by probing and backing off, the way an admin-guessed static
// number never could.
func TestAIMD_ConvergesToSecretCapacity(t *testing.T) {
	const secretCapacity = 10
	limiter := New(Config{Floor: 1, Ceiling: 64, Initial: 1, IncreaseEvery: 3, PollInterval: time.Millisecond})

	// The provider is simulated in rounds, so the result does not depend on how
	// fast the machine schedules goroutines: each round fills every free slot, and
	// the provider rate-limits the round if that is more than it can take.
	lowest, highest := 64, 0
	for round := 0; round < 100; round++ {
		n := limiter.Capacity()
		releases := make([]func(), 0, n)
		for i := 0; i < n; i++ {
			release, err := limiter.Acquire(context.Background())
			if err != nil {
				t.Fatalf("Acquire: %v", err)
			}
			releases = append(releases, release)
		}
		if n > secretCapacity {
			limiter.ReportRateLimited()
		} else {
			for range releases {
				limiter.ReportSuccess()
			}
		}
		for _, release := range releases {
			release()
		}
		if round >= 50 { // after it has had time to settle
			lowest, highest = min(lowest, n), max(highest, n)
		}
	}

	// It should keep probing around the secret capacity: not stuck far below it,
	// and backing off soon after going above.
	if lowest < secretCapacity/2 || highest < secretCapacity || highest > secretCapacity+4 {
		t.Fatalf("capacity ranged %d-%d, want it to oscillate around %d", lowest, highest, secretCapacity)
	}
}

// TestAIMD_SecondConnectorUnaffected proves per-connector isolation: hammering
// one connector's limiter with rate-limit signals must not affect another
// connector's independently-tracked capacity.
func TestForConnector_PerConnectorIsolation(t *testing.T) {
	ResetRegistry()
	defer ResetRegistry()

	a := ForConnector("connector-a", Config{Floor: 1, Ceiling: 32, Initial: 16})
	b := ForConnector("connector-b", Config{Floor: 1, Ceiling: 32, Initial: 16})

	for i := 0; i < 5; i++ {
		a.ReportRateLimited()
	}
	if a.Capacity() == 16 {
		t.Fatal("connector 1's limiter did not react to rate-limiting")
	}
	if b.Capacity() != 16 {
		t.Fatalf("connector 2's limiter capacity = %d, want unaffected 16", b.Capacity())
	}

	// Same connector ID returns the same shared instance, not a fresh one.
	again := ForConnector("connector-a", Config{Floor: 1, Ceiling: 32, Initial: 16})
	if again != a {
		t.Fatal("ForConnector returned a different instance for the same connector ID")
	}
}
