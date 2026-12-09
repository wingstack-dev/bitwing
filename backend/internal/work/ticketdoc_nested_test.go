package work

import (
	"errors"
	"strings"
	"testing"
)

func TestParseDocSectionsKeepsNestedHeadingsAndReportPreamble(t *testing.T) {
	body := strings.Join([]string{
		"# Closing report",
		"introductory context",
		"## Summary",
		"shipped the thing",
		"### Manual",
		"ran the binary",
		"## Done",
		"built it",
	}, "\n")

	d := ParseDocSections(body)
	if got, _ := d.Get(SecSummary); got != "shipped the thing\n### Manual\nran the binary" {
		t.Errorf("Summary = %q", got)
	}
	if got, _ := d.Get(SecDone); got != "built it" {
		t.Errorf("Done = %q", got)
	}
}

func TestParseDocSectionsIgnoresHeadingsInsideFencedCode(t *testing.T) {
	body := strings.Join([]string{
		"## Summary",
		"summary",
		"```markdown",
		"## Fake backtick section",
		"```",
		"~~~markdown",
		"## Fake tilde section",
		"~~~",
		"## Done",
		"done",
	}, "\n")

	d := ParseDocSections(body)
	if got, _ := d.Get(SecSummary); got != "summary\n```markdown\n## Fake backtick section\n```\n~~~markdown\n## Fake tilde section\n~~~" {
		t.Errorf("Summary = %q", got)
	}
	if !d.Filled(SecDone) {
		t.Fatal("a heading after fenced code should remain a report section")
	}
	if _, ok := d.Get("Fake backtick section"); ok {
		t.Error("a heading in backtick-fenced code became a section")
	}
	if _, ok := d.Get("Fake tilde section"); ok {
		t.Error("a heading in tilde-fenced code became a section")
	}
}

func TestValidateFinishReportRejectsExactAndAnnotatedDuplicate(t *testing.T) {
	body := strings.Join([]string{
		"## Summary",
		"first",
		"## Summary (again)",
		"second",
		"## Done",
		"done",
		"## Not done",
		"none",
		"## Follow-ups",
		"none",
		"## Decisions and tradeoffs",
		"none",
		"## Outbound Communications",
		"none",
	}, "\n")

	err := ValidateFinishReport(body)
	var duplicate *DuplicateSectionsError
	if !errors.As(err, &duplicate) {
		t.Fatalf("duplicate report headings should be rejected with DuplicateSectionsError, got %v", err)
	}
	if !strings.Contains(err.Error(), SecSummary) || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate error should name the canonical section: %v", err)
	}
}

func TestValidateFinishReportAllowsCanonicalHeadingsNestedInContent(t *testing.T) {
	body := strings.Join([]string{
		"## Summary",
		"shipped",
		"### Manual",
		"ran it",
		"## Done",
		"built it",
		"## Not done",
		"none",
		"## Follow-ups",
		"none",
		"## Decisions and tradeoffs",
		"none",
		"## Outbound Communications",
		"none",
	}, "\n")
	if err := ValidateFinishReport(body); err != nil {
		t.Fatalf("nested canonical heading should remain content: %v", err)
	}
}

func TestParseDocSectionsFencesWithCRLF(t *testing.T) {
	body := "## Summary\r\n```md\r\n## example\r\n```\r\n## Done\r\nshipped\r\n"
	d := ParseDocSections(body)
	if got, ok := d.Get(SecDone); !ok || got != "shipped" {
		t.Fatalf("Done=%q ok=%v", got, ok)
	}
}
