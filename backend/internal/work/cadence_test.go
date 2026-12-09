package work

import (
	"testing"
	"time"
)

func TestParseCadenceUnits(t *testing.T) {
	cases := map[string]time.Duration{
		"30m": 30 * time.Minute,
		"12h": 12 * time.Hour,
		"7d":  7 * 24 * time.Hour,
		"2w":  2 * 7 * 24 * time.Hour,
	}
	for input, want := range cases {
		got, err := parseCadence(input)
		if err != nil {
			t.Errorf("%s: %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("%s = %v, want %v", input, got, want)
		}
	}
}
