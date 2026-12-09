package work

import (
	"strings"
	"testing"
)

func TestExpressBoundsCheck(t *testing.T) {
	b := ExpressBounds{}
	tests := []struct {
		name        string
		files       int
		lines       int
		wantErr     bool
		wantContain string
	}{
		{name: "within bounds", files: 2, lines: 20, wantErr: false},
		{name: "at the file cap", files: DefaultExpressMaxFiles, lines: 1, wantErr: false},
		{name: "at the line cap", files: 1, lines: DefaultExpressMaxLines, wantErr: false},
		{name: "nothing staged", files: 0, lines: 0, wantErr: true, wantContain: "nothing staged"},
		{name: "too many files", files: DefaultExpressMaxFiles + 1, lines: 1, wantErr: true, wantContain: "files"},
		{name: "too many lines", files: 1, lines: DefaultExpressMaxLines + 1, wantErr: true, wantContain: "changed lines"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := b.Check(tt.files, tt.lines)
			if tt.wantErr != (err != nil) {
				t.Fatalf("Check(%d, %d) error = %v, wantErr %v", tt.files, tt.lines, err, tt.wantErr)
			}
			if tt.wantContain != "" && (err == nil || !strings.Contains(err.Error(), tt.wantContain)) {
				t.Fatalf("Check(%d, %d) error = %v, want containing %q", tt.files, tt.lines, err, tt.wantContain)
			}
		})
	}
}

func TestExpressBoundsZeroValueFallsBackToDefault(t *testing.T) {
	var b ExpressBounds
	if err := b.Check(DefaultExpressMaxFiles, DefaultExpressMaxLines); err != nil {
		t.Fatalf("zero-value bounds should accept a default-sized change, got %v", err)
	}
	if err := b.Check(DefaultExpressMaxFiles+1, 1); err == nil {
		t.Fatal("zero-value bounds should reject a change past the default file cap")
	}
}

func TestExpressBoundsCustomCeiling(t *testing.T) {
	b := ExpressBounds{MaxFiles: 1, MaxLines: 5}
	if err := b.Check(1, 5); err != nil {
		t.Fatalf("custom bounds should accept a change at the ceiling, got %v", err)
	}
	if err := b.Check(2, 1); err == nil {
		t.Fatal("custom bounds should reject a change past the custom file cap")
	}
}
