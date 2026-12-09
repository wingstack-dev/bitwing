package main

import (
	"strings"
	"testing"
)

func fillScaffold(s string) string {
	return strings.NewReplacer("<", "real ", ">", "").Replace(s)
}

// A scaffold that offers fewer sections than the validator demands bounces every author
// who fills `report --scaffold` and nothing else.
func TestScaffoldFilledExactlyPassesSubmit(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")

	scaffold := mustRunCLI(t, ticketCmd(), "report", "--scaffold", "-i", "BW-1", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "-b", fillScaffold(scaffold), "-o", "plain")
}

func TestReportCheckReportsTheVerdictWithoutStoringAnything(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "work", "-o", "plain")

	if _, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "--check", "-b", "## Summary\ns\n## Done\nd", "-o", "plain"); err == nil {
		t.Fatal("--check must reject an incomplete report body")
	}
	mustRunCLI(t, ticketCmd(), "report", "-i", "BW-1", "--check", "-b", validReport, "-o", "plain")
	if _, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "-o", "plain"); err == nil {
		t.Fatal("--check must not store the report it checks")
	}

	if _, err := runCLI(t, ticketCmd(), "report", "-i", "BW-1", "--check", "-o", "plain"); err == nil ||
		!strings.Contains(err.Error(), "--body") {
		t.Fatalf("--check without a body must say what to pass, got: %v", err)
	}
}
