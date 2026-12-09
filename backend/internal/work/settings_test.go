package work

import (
	"context"
	"path/filepath"
	"testing"
)

func TestKeyPrefixDefaultsToBW(t *testing.T) {
	t.Cleanup(func() { SetActiveKeyPrefix(DefaultKeyPrefix) })
	s := openTestStore(t)
	got, err := s.KeyPrefix(context.Background())
	if err != nil {
		t.Fatalf("KeyPrefix: %v", err)
	}
	if got != "BW" {
		t.Errorf("KeyPrefix on a fresh tracker = %q, want BW", got)
	}
	if k := TicketKey(12); k != "BW-12" {
		t.Errorf("TicketKey(12) = %q, want BW-12", k)
	}
}

func TestSetKeyPrefixPersistsActivatesAndNormalizes(t *testing.T) {
	t.Cleanup(func() { SetActiveKeyPrefix(DefaultKeyPrefix) })
	ctx := context.Background()
	s := openTestStore(t)

	got, err := s.SetKeyPrefix(ctx, "pay")
	if err != nil {
		t.Fatalf("SetKeyPrefix: %v", err)
	}
	if got != "PAY" {
		t.Errorf("SetKeyPrefix returned %q, want normalized PAY", got)
	}
	if k := TicketKey(12); k != "PAY-12" {
		t.Errorf("TicketKey(12) after set = %q, want PAY-12 (active prefix not updated)", k)
	}
	stored, err := s.KeyPrefix(ctx)
	if err != nil || stored != "PAY" {
		t.Errorf("KeyPrefix after set = %q, %v; want PAY, nil", stored, err)
	}
}

func TestOpenActivatesStoredPrefix(t *testing.T) {
	t.Cleanup(func() { SetActiveKeyPrefix(DefaultKeyPrefix) })
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tracker.db")

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := s.SetKeyPrefix(ctx, "PAY"); err != nil {
		t.Fatalf("set prefix: %v", err)
	}
	_ = s.Close()

	SetActiveKeyPrefix(DefaultKeyPrefix)
	s2, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	if got := ActiveKeyPrefix(); got != "PAY" {
		t.Errorf("ActiveKeyPrefix after reopen = %q, want PAY (Open did not load the stored prefix)", got)
	}
}

func TestValidateKeyPrefix(t *testing.T) {
	ok := map[string]string{"pay": "PAY", "BW": "BW", "api2": "API2", " ui ": "UI"}
	for in, want := range ok {
		got, err := ValidateKeyPrefix(in)
		if err != nil || got != want {
			t.Errorf("ValidateKeyPrefix(%q) = %q, %v; want %q, nil", in, got, err, want)
		}
	}
	for _, in := range []string{"", "G", "g", "2pay", "p-y", "pay!", "p y"} {
		if _, err := ValidateKeyPrefix(in); err == nil {
			t.Errorf("ValidateKeyPrefix(%q) succeeded, want error", in)
		}
	}
}

func TestParseTicketKeyHonorsActivePrefix(t *testing.T) {
	t.Cleanup(func() { SetActiveKeyPrefix(DefaultKeyPrefix) })
	SetActiveKeyPrefix("PAY")

	for _, in := range []string{"PAY-7", "pay-7", "7", " PAY-7 "} {
		id, err := ParseTicketKey(in)
		if err != nil || id != 7 {
			t.Errorf("ParseTicketKey(%q) = %d, %v; want 7, nil", in, id, err)
		}
	}
	if _, err := ParseTicketKey("BW-7"); err == nil {
		t.Error("ParseTicketKey(\"BW-7\") succeeded under PAY prefix, want error")
	}
}
