package work

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Canonical section headings. Matching is case-insensitive.
const (
	SecSummary    = "Summary"
	SecBackground = "Background"
	SecWhat       = "What"
	SecWhy        = "Why"
	SecDone       = "Done"
	SecNotDone    = "Not done"
	SecFollowUps  = "Follow-ups"
	SecDecisions  = "Decisions and tradeoffs"
	SecOutbound   = "Outbound Communications"
	// SecUnit records unit-test evidence. Optional: a change with no testable
	// surface leaves it out rather than writing "none".
	SecUnit = "Unit"
	// SecManual records integration-test evidence. Optional on the same terms as SecUnit.
	SecManual = "Manual"
)

// Background is scaffolded but not required, so the gate never rejects a
// legitimately small ticket for omitting it.
var createRequired = []string{SecSummary, SecWhat, SecWhy}

var createScaffolded = []string{SecSummary, SecBackground, SecWhat, SecWhy}

// An empty answer is written as "none", not omitted, so a reader knows the
// author considered each.
var finishRequired = []string{SecSummary, SecDone, SecNotDone, SecFollowUps, SecDecisions, SecOutbound}

// A superset of finishRequired: the two evidence sections render but are optional.
var finishOrder = []string{SecSummary, SecDone, SecUnit, SecManual, SecNotDone, SecFollowUps, SecDecisions, SecOutbound}

var headingRE = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.+?)\s*#*\s*$`)

// Stripping the angle-bracket scaffold guidance lets the validator treat an
// unedited scaffold as empty.
var placeholderRE = regexp.MustCompile(`<[^>]*>`)

// DocSections is a parsed markdown body indexed by heading, preserving heading
// order and looking them up case-insensitively.
type DocSections struct {
	order      []string
	content    map[string]string
	duplicates map[string][]string
}

func normalizeHeading(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// An exact match wins; otherwise a heading with a trailing annotation ("## Not
// done (staged)") resolves to its canonical section. Annotations may extend a
// header, never truncate it.
func (d DocSections) findKey(name string) (string, bool) {
	want := normalizeHeading(name)
	if _, ok := d.content[want]; ok {
		return want, true
	}
	for _, key := range d.order {
		if headingHasWordPrefix(key, want) {
			return key, true
		}
	}
	return "", false
}

func headingHasWordPrefix(heading, want string) bool {
	if !strings.HasPrefix(heading, want) {
		return false
	}
	rest := heading[len(want):]
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

var knownSections = []string{
	SecSummary, SecBackground, SecWhat, SecWhy, SecDone, SecNotDone,
	SecFollowUps, SecDecisions, SecOutbound, SecUnit, SecManual,
}

func canonicalHeading(s string) (string, bool) {
	normalized := normalizeHeading(s)
	for _, name := range knownSections {
		if headingHasWordPrefix(normalized, normalizeHeading(name)) {
			return name, true
		}
	}
	return "", false
}

// fenceDelimiter reports an opening or closing fenced-code delimiter. A closing
// delimiter is allowed only when it uses the same character and at least as
// many markers as the opening one.
func fenceDelimiter(line string, closing rune, openingLength int) (rune, int, bool) {
	line = strings.TrimSuffix(line, "\r")
	if len(line) > 0 {
		spaces := 0
		for spaces < len(line) && spaces < 4 && line[spaces] == ' ' {
			spaces++
		}
		if spaces > 3 {
			return 0, 0, false
		}
		line = line[spaces:]
	}
	if len(line) < 3 || (line[0] != '`' && line[0] != '~') {
		return 0, 0, false
	}
	marker := rune(line[0])
	length := 0
	for length < len(line) && rune(line[length]) == marker {
		length++
	}
	if length < 3 || (closing != 0 && marker != closing) || (openingLength > 0 && length < openingLength) {
		return 0, 0, false
	}
	if closing != 0 {
		for _, r := range line[length:] {
			if r != ' ' && r != '\t' {
				return 0, 0, false
			}
		}
		return marker, length, true
	}
	if marker == '`' && strings.ContainsRune(line[length:], '`') {
		return 0, 0, false
	}
	return marker, length, true
}

// ParseDocSections splits a markdown body into its report-level ATX-heading
// sections. The first canonical heading establishes the section level; deeper
// headings remain in that section's content. Text before the first heading is
// ignored, and a repeated heading keeps the first occurrence's content.
func ParseDocSections(body string) DocSections {
	d := DocSections{content: map[string]string{}, duplicates: map[string][]string{}}
	var cur string
	var buf []string
	sectionLevel := 0
	var fence rune
	fenceLength := 0
	flush := func() {
		if cur == "" {
			return
		}
		key := normalizeHeading(cur)
		if canonical, ok := canonicalHeading(cur); ok {
			canonicalKey := normalizeHeading(canonical)
			d.duplicates[canonicalKey] = append(d.duplicates[canonicalKey], cur)
		}
		if _, seen := d.content[key]; !seen {
			d.order = append(d.order, key)
			d.content[key] = strings.TrimSpace(strings.Join(buf, "\n"))
		}
		buf = nil
	}
	for _, line := range strings.Split(body, "\n") {
		if fence != 0 {
			if marker, _, ok := fenceDelimiter(line, fence, fenceLength); ok && marker == fence {
				fence = 0
				fenceLength = 0
			}
			if cur != "" {
				buf = append(buf, line)
			}
			continue
		}
		if marker, length, ok := fenceDelimiter(line, 0, 0); ok {
			fence = marker
			fenceLength = length
			if cur != "" {
				buf = append(buf, line)
			}
			continue
		}
		if m := headingRE.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			if sectionLevel == 0 {
				if _, ok := canonicalHeading(m[2]); ok {
					sectionLevel = level
				}
			}
			if sectionLevel == 0 || level != sectionLevel {
				if cur != "" {
					buf = append(buf, line)
				}
				continue
			}
			flush()
			cur = m[2]
			continue
		}
		if cur != "" {
			buf = append(buf, line)
		}
	}
	flush()
	return d
}

// Filled reports whether the named section carries real content. Whitespace and
// scaffold placeholders do not count.
func (d DocSections) Filled(name string) bool {
	key, ok := d.findKey(name)
	if !ok {
		return false
	}
	stripped := strings.TrimSpace(placeholderRE.ReplaceAllString(d.content[key], ""))
	return stripped != ""
}

func (d DocSections) Get(name string) (string, bool) {
	key, ok := d.findKey(name)
	if !ok {
		return "", false
	}
	return d.content[key], true
}

func missingSections(d DocSections, required []string) []string {
	var missing []string
	for _, name := range required {
		if !d.Filled(name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// ValidateCreateBody rejects a create body that omits a required section. A
// blank body is allowed: a title-only ticket carries its summary in the title.
func ValidateCreateBody(body string) error {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	if missing := missingSections(ParseDocSections(body), createRequired); len(missing) > 0 {
		return &MissingSectionsError{Kind: "create body", Missing: missing, Required: createRequired}
	}
	return nil
}

func ValidateFinishReport(body string) error {
	d := ParseDocSections(body)
	if duplicates := duplicateSections(d, finishOrder); len(duplicates) > 0 {
		return &DuplicateSectionsError{Kind: "closing report", Duplicates: duplicates}
	}
	if missing := missingSections(d, finishRequired); len(missing) > 0 {
		return &MissingSectionsError{Kind: "closing report", Missing: missing, Required: finishRequired}
	}
	return nil
}

func duplicateSections(d DocSections, names []string) []string {
	var duplicates []string
	for _, name := range names {
		if len(d.duplicates[normalizeHeading(name)]) > 1 {
			duplicates = append(duplicates, name)
		}
	}
	return duplicates
}

// DuplicateSectionsError identifies canonical sections that occur more than
// once in a report, including exact and annotated variants.
type DuplicateSectionsError struct {
	Kind       string
	Duplicates []string
}

func (e *DuplicateSectionsError) Error() string {
	return fmt.Sprintf("%s has duplicate canonical section heading(s): %s", e.Kind, strings.Join(e.Duplicates, ", "))
}

// IsFinishReport identifies a closing report by the Summary and Done headings
// no other comment uses, which is how the latest report is found without a
// separate store.
func IsFinishReport(body string) bool {
	d := ParseDocSections(body)
	_, hasSummary := d.Get(SecSummary)
	_, hasDone := d.Get(SecDone)
	return hasSummary && hasDone
}

// MissingSectionsError names the sections a body still owes, and the complete
// shape it is measured against when Missing does not already spell it out.
type MissingSectionsError struct {
	Kind     string
	Missing  []string
	Required []string
}

func (e *MissingSectionsError) Error() string {
	msg := fmt.Sprintf("%s is missing required section(s): %s", e.Kind, strings.Join(e.Missing, ", "))
	if len(e.Required) > len(e.Missing) {
		msg += fmt.Sprintf("\n  a complete %s has: %s", e.Kind, strings.Join(e.Required, ", "))
	}
	return msg
}

// The scaffolds print these and the gates quote them back, so the ask is worded once.
var createHints = map[string]string{
	SecSummary:    "one or two plain sentences: what this is and why it matters",
	SecBackground: "the context or problem that makes it needed",
	SecWhat:       "the scope: what will change",
	SecWhy:        "the value: what it unlocks or fixes",
}

var finishHints = map[string]string{
	SecSummary:   "one or two plain sentences: what actually happened",
	SecDone:      "what was accomplished",
	SecNotDone:   "what was deliberately left out, or 'none'",
	SecFollowUps: "leftover work, each linked to its BW-n, or 'none'",
	SecDecisions: "the key calls and what they cost, or 'none'",
	SecOutbound:  "messages to send as a result, with recipients and status, or 'none'",
	SecUnit:      "the tests added or changed, and what each pins",
	SecManual:    "the commands run and their observed results, reproducible by a reader",
}

// IsFinishEvidenceSection marks the optional test-evidence sections. A renderer
// omits an empty one rather than showing "-": blank means not applicable, not skipped.
func IsFinishEvidenceSection(name string) bool {
	return name == SecUnit || name == SecManual
}

// CreateScaffold returns the create-body template with guidance under each heading.
func CreateScaffold() string {
	return scaffold(createScaffolded, createHints)
}

// FinishScaffold returns the closing-report template: every section a report
// owes plus the two optional test-evidence sections.
func FinishScaffold() string {
	return scaffold(finishOrder, finishHints)
}

// Guidance is angle-bracketed so the validator reads an unedited template as unfilled.
func scaffold(sections []string, hints map[string]string) string {
	var b strings.Builder
	for i, name := range sections {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "## %s\n<%s>", name, hints[name])
	}
	b.WriteString("\n")
	return b.String()
}

// TicketReport is the structured view of a ticket's closing report, derived
// from the report comment a human reads as prose.
type TicketReport struct {
	Ticket    string            `json:"ticket"`
	Author    string            `json:"author"`
	CreatedAt time.Time         `json:"created_at"`
	Sections  map[string]string `json:"sections"`
}

// FinishSectionOrder is the canonical render order, evidence sections included.
func FinishSectionOrder() []string {
	return append([]string(nil), finishOrder...)
}

// FinishRequiredSections names the headings a closing report must carry, in
// render order. Help text and docs quote it so the stated shape cannot drift
// from the one the gate enforces.
func FinishRequiredSections() []string {
	return append([]string(nil), finishRequired...)
}
