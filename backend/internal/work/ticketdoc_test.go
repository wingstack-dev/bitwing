package work

import (
	"errors"
	"strings"
	"testing"
)

func TestParseDocSectionsSplitsByHeading(t *testing.T) {
	body := "## Summary\nthe what and why\n\n## What\nthe scope\nmore scope\n\n## Why\nthe value\n"
	d := ParseDocSections(body)
	if c, _ := d.Get(SecSummary); c != "the what and why" {
		t.Errorf("Summary = %q", c)
	}
	if c, _ := d.Get(SecWhat); c != "the scope\nmore scope" {
		t.Errorf("What = %q", c)
	}
	if c, _ := d.Get(SecWhy); c != "the value" {
		t.Errorf("Why = %q", c)
	}
}

func TestParseDocSectionsCaseInsensitive(t *testing.T) {
	d := ParseDocSections("## summary\nlower heading\n")
	if !d.Filled(SecSummary) {
		t.Fatal("a lower-case heading must match the canonical name")
	}
}

func TestParseDocSectionsIgnoresPreamble(t *testing.T) {
	d := ParseDocSections("loose text before any heading\n## Summary\nreal\n")
	if _, ok := d.Get("loose text before any heading"); ok {
		t.Error("text before the first heading must not become a section")
	}
	if !d.Filled(SecSummary) {
		t.Error("Summary after preamble should still parse")
	}
}

func TestFilledTreatsPlaceholderAsEmpty(t *testing.T) {
	d := ParseDocSections("## Summary\n<one or two plain sentences>\n")
	if d.Filled(SecSummary) {
		t.Error("an unedited scaffold placeholder must read as unfilled")
	}
}

func TestFilledAcceptsAnnotatedHeader(t *testing.T) {
	d := ParseDocSections("## Not done (STAGED -- recommend a follow-up)\nleft the migration\n")
	if !d.Filled(SecNotDone) {
		t.Error("a trailing annotation on a header must still satisfy the canonical section")
	}
}

func TestGetReturnsAnnotatedHeaderContent(t *testing.T) {
	d := ParseDocSections("## Not done (staged)\nleft the migration\n")
	c, ok := d.Get(SecNotDone)
	if !ok || c != "left the migration" {
		t.Errorf("annotated header should resolve to canonical section content, got %q ok=%v", c, ok)
	}
}

func TestFilledRejectsLongerWordHeader(t *testing.T) {
	d := ParseDocSections("## Not doneness\nunrelated\n")
	if d.Filled(SecNotDone) {
		t.Error("a header that extends the name into a different word must not match")
	}
}

func TestValidateFinishReportAcceptsAnnotatedHeaders(t *testing.T) {
	body := strings.Join([]string{
		"## Summary\nshipped the thing",
		"## Done\nbuilt it",
		"## Not done (staged -- recommend a follow-up)\nnone blocking",
		"## Follow-ups\nnone",
		"## Decisions and tradeoffs (one call)\nprefix matching over strict headers",
		"## Outbound Communications\nmessaged agent-maple",
	}, "\n\n")
	if err := ValidateFinishReport(body); err != nil {
		t.Errorf("annotated section headers should pass the finish gate: %v", err)
	}
}

func TestValidateCreateBodyAllowsBlank(t *testing.T) {
	if err := ValidateCreateBody(""); err != nil {
		t.Errorf("a title-only ticket (blank body) must pass: %v", err)
	}
	if err := ValidateCreateBody("   \n  "); err != nil {
		t.Errorf("a whitespace body must pass as blank: %v", err)
	}
}

func TestValidateCreateBodyRejectsUnstructured(t *testing.T) {
	err := ValidateCreateBody("just some freeform prose, no headings")
	var mse *MissingSectionsError
	if !errors.As(err, &mse) {
		t.Fatalf("unstructured body should fail with MissingSectionsError, got %v", err)
	}
	for _, want := range []string{SecSummary, SecWhat, SecWhy} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should name missing %q: %s", want, err.Error())
		}
	}
}

func TestValidateCreateBodyAcceptsRequiredTrio(t *testing.T) {
	body := "## Summary\ns\n## What\nw\n## Why\ny\n"
	if err := ValidateCreateBody(body); err != nil {
		t.Errorf("Summary/What/Why should satisfy the create gate: %v", err)
	}
}

func TestValidateCreateBodyDoesNotRequireBackground(t *testing.T) {
	body := "## Summary\ns\n## What\nw\n## Why\ny\n"
	if err := ValidateCreateBody(body); err != nil {
		t.Errorf("Background is optional; body without it must pass: %v", err)
	}
}

func TestValidateFinishReportRequiresAllSections(t *testing.T) {
	err := ValidateFinishReport("## Summary\ns\n## Done\nd\n")
	var mse *MissingSectionsError
	if !errors.As(err, &mse) {
		t.Fatalf("a partial report should fail, got %v", err)
	}
	for _, want := range []string{SecNotDone, SecFollowUps, SecDecisions, SecOutbound} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should name missing %q: %s", want, err.Error())
		}
	}
}

func TestValidateFinishReportNamesTheCompleteShape(t *testing.T) {
	err := ValidateFinishReport("## Summary\ns\n## Done\nd\n")
	if err == nil {
		t.Fatal("a partial report should fail")
	}
	want := "a complete closing report has: " + strings.Join(FinishRequiredSections(), ", ")
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error should quote the full shape %q: %s", want, err.Error())
	}
}

func TestValidateFinishReportAcceptsNoneAnswers(t *testing.T) {
	body := strings.Join([]string{
		"## Summary\nshipped the thing",
		"## Done\nbuilt it",
		"## Not done\nnone",
		"## Follow-ups\nnone",
		"## Decisions and tradeoffs\nnone",
		"## Outbound Communications\nnone",
	}, "\n\n")
	if err := ValidateFinishReport(body); err != nil {
		t.Errorf("'none' answers satisfy completeness: %v", err)
	}
}

func TestScaffoldsValidateAfterFilling(t *testing.T) {
	if err := ValidateCreateBody(CreateScaffold()); err == nil {
		t.Error("an unedited create scaffold must fail the gate")
	}
	if err := ValidateFinishReport(FinishScaffold()); err == nil {
		t.Error("an unedited finish scaffold must fail the gate")
	}
	if err := ValidateCreateBody(fillScaffold(CreateScaffold())); err != nil {
		t.Errorf("a filled create scaffold should pass: %v", err)
	}
	if err := ValidateFinishReport(fillScaffold(FinishScaffold())); err != nil {
		t.Errorf("a filled finish scaffold should pass: %v", err)
	}
}

func fillScaffold(s string) string {
	return strings.NewReplacer("<", "real ", ">", "").Replace(s)
}

// The scaffold prompts for test evidence; the validator asks only for the
// structural sections.
func TestFinishScaffoldPromptsForEvidenceWithoutRequiringIt(t *testing.T) {
	scaffold := FinishScaffold()
	for _, wanted := range []string{"## " + SecSummary, "## " + SecUnit, "## " + SecManual} {
		if !strings.Contains(scaffold, wanted) {
			t.Errorf("the scaffold must prompt for %q:\n%s", wanted, scaffold)
		}
	}
	structuralOnly := strings.Join([]string{
		"## " + SecSummary, "did the thing",
		"## " + SecDone, "the thing",
		"## " + SecNotDone, "none",
		"## " + SecFollowUps, "none",
		"## " + SecDecisions, "none",
		"## " + SecOutbound, "none",
	}, "\n")
	if err := ValidateFinishReport(structuralOnly); err != nil {
		t.Errorf("a report with no testable surface owes no evidence sections: %v", err)
	}
}

func TestIsFinishReport(t *testing.T) {
	if !IsFinishReport("## Summary\ns\n## Done\nd\n") {
		t.Error("Summary + Done should mark a comment as a closing report")
	}
	if IsFinishReport("Verification report\nSummary: did stuff\nUnit: tests\nManual: ran it") {
		t.Error("a prose verification report is not a closing report")
	}
	if IsFinishReport("## Summary\nonly summary, no done") {
		t.Error("Summary alone is not a closing report")
	}
}
