package jobs

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestRaceStepTimeoutExceedsGoDefault(t *testing.T) {
	if goTestRaceTimeout <= 10*time.Minute {
		t.Fatalf("race timeout %s must exceed go test's default 10m per-package ceiling", goTestRaceTimeout)
	}
	want := "-timeout " + goTestRaceTimeout.String()
	if !strings.Contains(raceModuleCmd, want) {
		t.Fatalf("race command must carry %q, got: %q", want, raceModuleCmd)
	}
}

func TestWithGateSlotsBoundsConcurrencyToSlotCount(t *testing.T) {
	const slots = 2
	held := make(chan struct{}, slots)
	release := make(chan struct{})

	for i := 0; i < slots; i++ {
		go func() {
			_ = withGateSlots("test-slots-cap", slots, func() error {
				held <- struct{}{}
				<-release
				return nil
			})
		}()
	}
	for i := 0; i < slots; i++ {
		select {
		case <-held:
		case <-time.After(2 * time.Second):
			t.Fatalf("holder %d did not acquire one of %d slots", i, slots)
		}
	}

	overflowRan := make(chan struct{})
	go func() {
		_ = withGateSlots("test-slots-cap", slots, func() error {
			close(overflowRan)
			return nil
		})
	}()
	select {
	case <-overflowRan:
		t.Fatal("an acquisition beyond the slot count ran while all slots were held")
	case <-time.After(150 * time.Millisecond):
	}

	close(release)
	select {
	case <-overflowRan:
	case <-time.After(2 * time.Second):
		t.Fatal("the overflow acquisition did not run after a slot freed")
	}
}

func TestWithGateSlotsSingleSlotSerializes(t *testing.T) {
	held := make(chan struct{})
	release := make(chan struct{})
	secondRan := make(chan struct{})

	go func() {
		_ = withGateSlots("test-serialize", 1, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	go func() {
		_ = withGateSlots("test-serialize", 1, func() error {
			close(secondRan)
			return nil
		})
	}()

	select {
	case <-secondRan:
		t.Fatal("second acquisition ran while the first still held the only slot")
	case <-time.After(150 * time.Millisecond):
	}

	close(release)
	select {
	case <-secondRan:
	case <-time.After(2 * time.Second):
		t.Fatal("second acquisition did not run after the first released")
	}
}

func TestWithGateSlotsDistinctStepsDoNotBlock(t *testing.T) {
	held := make(chan struct{})
	release := make(chan struct{})
	otherRan := make(chan struct{})

	go func() {
		_ = withGateSlots("test-step-a", 1, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	go func() {
		_ = withGateSlots("test-step-b", 1, func() error {
			close(otherRan)
			return nil
		})
	}()

	select {
	case <-otherRan:
	case <-time.After(2 * time.Second):
		t.Fatal("a distinct step name must not block on another step's slot")
	}
	close(release)
}

// The empty SHA is the "could not resolve HEAD" sentinel and never skips.
func TestRaceMarkerHonorsOnlyRecordedSHA(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	recordRacePassed("abc123")
	if !racePassedRecently("abc123") {
		t.Fatal("a just-recorded race pass must be honored for its SHA")
	}
	if racePassedRecently("def456") {
		t.Fatal("a SHA that never passed must not be honored")
	}
	if racePassedRecently("") {
		t.Fatal("the empty SHA must never be honored")
	}
	recordRacePassed("")
	if racePassedRecently("") {
		t.Fatal("recording the empty SHA must be a no-op")
	}
}

func TestRaceMarkerExpiresAfterTTL(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	recordRacePassed("abc123")
	stale := time.Now().Add(-raceMarkerTTL - time.Minute)
	if err := os.Chtimes(raceMarkerPath("abc123"), stale, stale); err != nil {
		t.Fatal(err)
	}
	if racePassedRecently("abc123") {
		t.Fatal("a marker older than the TTL must not be honored")
	}
}

func TestRaceSkipDecision(t *testing.T) {
	tests := []struct {
		name        string
		boundary    string
		passed      bool
		wantSkip    bool
		wantMessage string
	}{
		{name: "review handoff defers", boundary: reviewHandoffBoundary, wantSkip: true, wantMessage: "remains required at merge"},
		{name: "exact revision reuses", passed: true, wantSkip: true, wantMessage: "exact clean revision"},
		{name: "merge boundary runs", wantSkip: false},
		{name: "unknown boundary runs", boundary: "other", wantSkip: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, message := raceSkipDecision(tt.boundary, tt.passed)
			if got != tt.wantSkip {
				t.Fatalf("skip = %v, want %v", got, tt.wantSkip)
			}
			if tt.wantMessage != "" && !strings.Contains(message, tt.wantMessage) {
				t.Fatalf("message %q does not contain %q", message, tt.wantMessage)
			}
			if !tt.wantSkip && message != "" {
				t.Fatalf("non-skip message = %q, want empty", message)
			}
		})
	}
}

func TestGateConcurrency(t *testing.T) {
	t.Setenv("BITWING_GATE_SLOTS", "7")
	if got := gateConcurrency(); got != 7 {
		t.Fatalf("explicit override: got %d, want 7", got)
	}

	t.Setenv("BITWING_GATE_SLOTS", "0")
	if got := gateConcurrency(); got < 2 {
		t.Fatalf("invalid override should fall back to a default of at least 2, got %d", got)
	}

	t.Setenv("BITWING_GATE_SLOTS", "notanumber")
	if got := gateConcurrency(); got < 2 {
		t.Fatalf("non-numeric override should fall back to a default of at least 2, got %d", got)
	}
}
