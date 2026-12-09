package main

import (
	"strings"
	"testing"
)

func TestParseMessageFlag(t *testing.T) {
	cases := []struct {
		name             string
		in               string
		wantErrSubstring string
	}{
		{"plain feat", "feat: add thing", ""},
		{"plain perf", "perf: speed up", ""},
		{"plain build", "build: bump deps", ""},
		{"plain ci", "ci: tweak workflow", ""},
		{"plain style", "style: gofmt", ""},
		{"scope", "feat(api): add endpoint", ""},
		{"breaking", "feat!: drop v1", ""},
		{"scope + breaking", "feat(orchestrator)!: rename run API", ""},
		{"perf scope + breaking", "perf(db)!: shard tables", ""},

		{"no colon", "feat add thing", "conventional format"},
		{"bad type", "frobnicate: do thing", "invalid commit type"},
		{"empty scope", "feat(): boom", "scope cannot be empty"},
		{"unclosed scope", "feat(api: boom", "invalid scope syntax"},
		{"over the limit", "feat: " + strings.Repeat("x", 74), "is 80 characters, 8 over the 72-character limit"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := parseMessageFlag(c.in)
			if c.wantErrSubstring == "" {
				if err != nil {
					t.Fatalf("parseMessageFlag(%q) unexpected err: %v", c.in, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("parseMessageFlag(%q) expected err containing %q, got nil", c.in, c.wantErrSubstring)
			}
			if !strings.Contains(err.Error(), c.wantErrSubstring) {
				t.Fatalf("parseMessageFlag(%q) err = %v, want substring %q", c.in, err, c.wantErrSubstring)
			}
		})
	}
}

func TestCommitHelpStatesTheSubjectLimit(t *testing.T) {
	want := "72 characters"
	if long := gitCommitCmd().Long; !strings.Contains(long, want) {
		t.Errorf("tools git commit --help does not state the subject limit %q:\n%s", want, long)
	}
}
