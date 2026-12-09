package docs

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestPagesLoadInReadingOrder(t *testing.T) {
	pages := Pages()
	if len(pages) == 0 {
		t.Fatal("no pages embedded")
	}
	var got []string
	for _, p := range pages {
		got = append(got, p.Slug)
	}
	for i, want := range order {
		if i >= len(got) || got[i] != want {
			t.Fatalf("reading order %v does not lead the index %v", order, got)
		}
	}
}

func TestFindReportsAMissingSlug(t *testing.T) {
	if _, ok := Find("no-such-page"); ok {
		t.Error("Find claimed a page that does not exist")
	}
	if _, ok := Find(""); ok {
		t.Error("Find claimed a page for the empty slug")
	}
}

func TestTitleAndBlurbReadTheHeadingAndFirstParagraph(t *testing.T) {
	cases := []struct {
		name                 string
		md                   string
		wantTitle, wantBlurb string
	}{
		{
			name:      "heading then paragraph",
			md:        "# Title\n\nFirst line\nsecond line\n\nlater\n",
			wantTitle: "Title",
			wantBlurb: "First line second line",
		},
		{
			name:      "markers stripped from the blurb",
			md:        "# T\n\nRun `bitwing inbox` for **everything**.\n",
			wantTitle: "T",
			wantBlurb: "Run bitwing inbox for everything.",
		},
		{name: "no heading", md: "just prose\n"},
		{name: "heading with no body", md: "# Only\n", wantTitle: "Only"},
		{name: "empty", md: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, blurb := titleAndBlurb(tc.md)
			if title != tc.wantTitle || blurb != tc.wantBlurb {
				t.Errorf("got (%q, %q), want (%q, %q)", title, blurb, tc.wantTitle, tc.wantBlurb)
			}
		})
	}
}

func TestHTMLRendersTheSupportedSubset(t *testing.T) {
	cases := []struct{ name, md, want string }{
		{"heading", "# H", "<h1>H</h1>"},
		{"subheading", "## H", "<h2>H</h2>"},
		{"heading depth stops at h4", "##### H", "<h4>H</h4>"},
		{"paragraph joins soft wraps", "one\ntwo", "<p>one two</p>"},
		{"bullets", "- a\n- b", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>"},
		{"star bullets", "* a\n* b", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>"},
		{"numbered list", "1. a\n2. b", "<ol>\n<li>a</li>\n<li>b</li>\n</ol>"},
		{"numbered list hash continuation", "1. a\n##tag", "<ol>\n<li>a ##tag</li>\n</ol>"},
		{"bare hash continuation", "* a\n#", "<ul>\n<li>a #</li>\n</ul>"},
		{"heading closes list", "- a\n## H", "<ul>\n<li>a</li>\n</ul>\n<h2>H</h2>"},
		{"inline code", "a `b` c", "<code>b</code>"},
		{"bold", "a **b** c", "<strong>b</strong>"},
		{"fenced code", "```\nraw\n```", "<pre><code>raw\n</code></pre>"},
		{"link", "[t](https://example.com)", `<a href="https://example.com">t</a>`},
		{"site-local link", "[t](/x)", `<a href="/x">t</a>`},
		{"page link", "[t](/docs?p=contracts)", `<a href="/docs?p=contracts">t</a>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(Page{Body: tc.md}.HTML()); !strings.Contains(got, tc.want) {
				t.Errorf("rendering %q gave %q, want it to contain %q", tc.md, got, tc.want)
			}
		})
	}
}

func TestPipeTablesRenderAsTables(t *testing.T) {
	const md = "| Variable | Effect |\n|---|---|\n| `A` | does a |\n| `B` | does b |"
	const want = "<table>\n" +
		"<tr><th>Variable</th><th>Effect</th></tr>\n" +
		"<tr><td><code>A</code></td><td>does a</td></tr>\n" +
		"<tr><td><code>B</code></td><td>does b</td></tr>\n" +
		"</table>\n"
	if got := string(Page{Body: md}.HTML()); got != want {
		t.Errorf("rendering %q gave %q, want %q", md, got, want)
	}
}

func TestTableWithoutASeparatorRowIsAllData(t *testing.T) {
	const md = "| a | b |\n| c | d |"
	got := string(Page{Body: md}.HTML())
	if strings.Contains(got, "<th>") {
		t.Errorf("rendering %q invented a header row: %q", md, got)
	}
	if !strings.Contains(got, "<tr><td>a</td><td>b</td></tr>") {
		t.Errorf("rendering %q dropped the first row: %q", md, got)
	}
}

// The honesty gate marks design regions with HTML comments.
func TestHTMLCommentsAreDropped(t *testing.T) {
	cases := []struct{ name, md string }{
		{"one line", "<!-- design:begin -->\nprose\n"},
		{"spanning lines", "<!-- design:begin\nstill inside\n-->\nprose\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(Page{Body: tc.md}.HTML())
			if strings.Contains(got, "design:begin") || strings.Contains(got, "still inside") {
				t.Errorf("rendering %q published the comment: %q", tc.md, got)
			}
			if !strings.Contains(got, "<p>prose</p>") {
				t.Errorf("rendering %q lost the prose after the comment: %q", tc.md, got)
			}
		})
	}
}

func TestHTMLRendersAWrappedBulletAsOneItem(t *testing.T) {
	const md = "- a bullet that runs\n  onto a second line\n- a second bullet"
	const want = "<ul>\n<li>a bullet that runs onto a second line</li>\n<li>a second bullet</li>\n</ul>\n"
	if got := string(Page{Body: md}.HTML()); got != want {
		t.Errorf("rendering %q gave %q, want %q", md, got, want)
	}
}

// A <p> inside a <ul> is a wrapped bullet the renderer read as a paragraph.
func TestShippedPagesPutNoParagraphInsideAList(t *testing.T) {
	for _, p := range Pages() {
		rendered := string(p.HTML())
		for {
			open := strings.Index(rendered, "<ul>")
			if open < 0 {
				break
			}
			end := strings.Index(rendered[open:], "</ul>")
			if end < 0 {
				t.Fatalf("docs page %q left a list open", p.Slug)
			}
			if strings.Contains(rendered[open:open+end], "<p>") {
				t.Errorf("docs page %q renders a <p> inside a <ul>: %q",
					p.Slug, rendered[open:open+end])
			}
			rendered = rendered[open+end:]
		}
	}
}

// Catches constructs that leave nothing behind in the output, which
// TestShippedPagesLeaveNoBlockMarkerInTheProse cannot.
func TestShippedPagesUseOnlyBlockSyntaxTheRendererImplements(t *testing.T) {
	for _, p := range Pages() {
		for _, found := range unsupportedBlocks(p.Body) {
			t.Errorf("docs page %q uses %s", p.Slug, found)
		}
	}
}

func unsupportedBlocks(body string) []string {
	var found []string
	inCode, inList := false, false
	for i, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		item := strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") ||
			orderedMarker(trimmed) > 0
		indented := line != trimmed &&
			(strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t"))
		report := func(what string) {
			found = append(found, fmt.Sprintf("%s on line %d: %q", what, i+1, trimmed))
		}
		switch {
		case trimmed == "":
			inList = false
		case strings.HasPrefix(trimmed, ">"):
			report("a blockquote")
		case item && line != trimmed:
			report("a nested list item")
		case isRule(trimmed):
			report("a thematic break or setext underline")
		// safety: inside a list an indent is the wrap of the item above it.
		case indented && !inList:
			report("an indented code block")
		case strings.HasPrefix(trimmed, "<") && !strings.HasPrefix(trimmed, "<!--"):
			report("a raw HTML block")
		}
		if item {
			inList = true
		}
	}
	return found
}

func isRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	for _, c := range []string{"-", "=", "_", "*"} {
		if strings.Trim(trimmed, c) == "" {
			return true
		}
	}
	return false
}

func TestUnsupportedBlockScanNamesEachConstructTheRendererLacks(t *testing.T) {
	unsupported := []struct{ name, md string }{
		{"blockquote", "> quoted\n"},
		{"nested bullet", "- top\n  - nested\n"},
		{"nested numbered item", "- top\n  1. nested\n"},
		{"thematic break", "prose\n\n---\n\nmore\n"},
		{"setext underline", "Heading\n=======\n"},
		{"indented code block", "prose\n\n    indented\n"},
		{"raw HTML block", `<div class="x">` + "\n"},
	}
	for _, tc := range unsupported {
		t.Run(tc.name, func(t *testing.T) {
			if got := unsupportedBlocks(tc.md); len(got) == 0 {
				t.Errorf("the scan passes %q, which the renderer has no case for", tc.md)
			}
		})
	}

	supported := []struct{ name, md string }{
		{"table", "| a | b |\n|---|---|\n| c | d |\n"},
		{"headings", "# One\n\n## Two\n"},
		{"bullets and their wraps", "- one\n  wrapped onto a second line\n- two\n"},
		{"numbered list", "1. one\n2. two\n"},
		{"markers inside a fence", "```\n> not a quote\n    indented\n<div>\n```\n"},
		{"comment", "<!-- design:begin -->\n"},
	}
	for _, tc := range supported {
		t.Run(tc.name, func(t *testing.T) {
			if got := unsupportedBlocks(tc.md); len(got) > 0 {
				t.Errorf("the scan refuses %q, which the renderer implements: %v", tc.md, got)
			}
		})
	}
}

// Catches a construct nobody listed. Code spans are excluded, being the one
// place a marker is meant to survive verbatim.
func TestShippedPagesLeaveNoBlockMarkerInTheProse(t *testing.T) {
	for _, p := range Pages() {
		for _, text := range prose(string(p.HTML())) {
			if strings.Contains(text, "|") {
				t.Errorf("docs page %q renders a pipe into its prose, so a table was not read as one: %q",
					p.Slug, head(text))
			}
			if m := leadingMarker(text); m != "" {
				t.Errorf("docs page %q renders prose opening with the block marker %q: %q",
					p.Slug, m, head(text))
			}
		}
	}
}

func prose(rendered string) []string {
	var out []string
	for _, tag := range []string{"p", "li"} {
		openTag, closeTag := "<"+tag+">", "</"+tag+">"
		rest := rendered
		for {
			i := strings.Index(rest, openTag)
			if i < 0 {
				break
			}
			rest = rest[i+len(openTag):]
			j := strings.Index(rest, closeTag)
			if j < 0 {
				break
			}
			out = append(out, stripCodeSpans(rest[:j]))
			rest = rest[j+len(closeTag):]
		}
	}
	return out
}

func stripCodeSpans(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "<code>")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		j := strings.Index(s[i:], "</code>")
		if j < 0 {
			return b.String()
		}
		s = s[i+j+len("</code>"):]
	}
}

func leadingMarker(text string) string {
	text = strings.TrimSpace(text)
	for _, m := range []string{"&gt;", "|", "#", "- ", "* "} {
		if strings.HasPrefix(text, m) {
			return m
		}
	}
	if n := orderedMarker(text); n > 0 {
		return text[:n]
	}
	return ""
}

func head(s string) string {
	r := []rune(s)
	if len(r) > 90 {
		return string(r[:90]) + "..."
	}
	return s
}

func TestHTMLNeverEmitsUntrustedMarkup(t *testing.T) {
	cases := []struct{ name, md, unwanted string }{
		{"raw tag in prose", "<script>alert(1)</script>", "<script>"},
		{"tag inside a code fence", "```\n<script>\n```", "<script>"},
		{"javascript href", "[t](javascript:alert(1))", "<a href"},
		{"data href", "[t](data:text/html,x)", "<a href"},
		{"quote in a link text", `[a"b](https://x)`, `"b"`},
		{"protocol-relative href resolves offsite", "[t](//evil.example)", "<a href"},
		{"protocol-relative href with a third slash", "[t](///evil.example)", "<a href"},
		{"authority written with a backslash", `[t](/\evil.example)`, "<a href"},
		{"authority written with a backslash and a slash", `[t](/\/evil.example)`, "<a href"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(Page{Body: tc.md}.HTML()); strings.Contains(got, tc.unwanted) {
				t.Errorf("rendering %q emitted %q, which must be escaped: %q", tc.md, tc.unwanted, got)
			}
		})
	}
}

func TestSafeHrefAdmitsOnlyTargetsThatResolveOnSite(t *testing.T) {
	cases := []struct {
		href string
		want bool
	}{
		{"/page", true},
		{"/", true},
		{"/a/b?p=x#frag", true},
		{"https://example.com", true},
		{"http://example.com/x", true},
		// safety: one leading backslash is a path on this host, as the browser
		// reads it.
		{`\evil.example`, true},
		{`/a\b`, true},
		{"//evil.example", false},
		{"///evil.example", false},
		{`/\evil.example`, false},
		{`/\/evil.example`, false},
		{`/\\evil.example`, false},
		{`\\evil.example`, false},
		// safety: browsers trim spaces and drop embedded tabs before resolving.
		{" //evil.example", false},
		{"/\t/evil.example", false},
		{"javascript:alert(1)", false},
		{"data:text/html,x", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := safeHref(tc.href); got != tc.want {
			t.Errorf("safeHref(%q) = %v, want %v", tc.href, got, tc.want)
		}
	}
}

func TestHTMLClosesAnUnterminatedBlock(t *testing.T) {
	for _, md := range []string{"```\nopen", "- a", "1. a", "| a | b |", "<!-- open"} {
		got := string(Page{Body: md}.HTML())
		if strings.Count(got, "<pre>") != strings.Count(got, "</pre>") ||
			strings.Count(got, "<ul>") != strings.Count(got, "</ul>") ||
			strings.Count(got, "<ol>") != strings.Count(got, "</ol>") ||
			strings.Count(got, "<table>") != strings.Count(got, "</table>") {
			t.Errorf("rendering %q left a block open: %q", md, got)
		}
	}
}

func TestHandlerServesTheIndexAndOnePage(t *testing.T) {
	h := Handler()
	first := Pages()[0]

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("index status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "?p="+first.Slug) {
		t.Error("the index does not link its first page")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs?p="+first.Slug, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("page status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<h1>"+first.Title+"</h1>") {
		t.Errorf("the page response does not render %q as a heading", first.Title)
	}
}

func TestHandlerRejectsAnUnknownSlug(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs?p=nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown slug status %d, want 404", rec.Code)
	}
}

// A refused href loses its anchor silently, keeping only the link text.
func TestShippedPagesEmitEveryLinkAsAnAnchor(t *testing.T) {
	link := regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
	for _, p := range Pages() {
		for _, m := range link.FindAllStringSubmatch(p.Body, -1) {
			if !safeHref(m[1]) {
				t.Errorf("docs page %q links %q, which safeHref refuses, so it renders as plain text",
					p.Slug, m[1])
			}
		}
	}
}

func TestTheIndexLinksEveryPage(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	body := rec.Body.String()
	for _, p := range Pages() {
		if !strings.Contains(body, "?p="+p.Slug) {
			t.Errorf("the index does not link page %q", p.Slug)
		}
	}
}

// private lists what a published docs page may never carry. The host pattern
// requires the host to start its token, so .env.local reads as a filename.
var private = []struct {
	name string
	pat  *regexp.Regexp
}{
	{"a ticket identifier", regexp.MustCompile(`\b[A-Z]{2,}-\d+\b`)},
	{"an absolute home path", regexp.MustCompile(`/(Users|home)/[a-z]`)},
	{"a tailnet or LAN host", regexp.MustCompile("(^|[\\s\"'`(])[\\w-]+\\.(ts\\.net|local)\\b")},
	{"a vault path", regexp.MustCompile(`(?i)(?:^|/)(?:vaults?|notes)/[a-z][a-z0-9_-]*`)},
	{"a bearer token or key", regexp.MustCompile(`(?i)\b(api[_-]?key|secret[_-]?key|bearer|password)\s*[:=]\s*\S`)},
}

func TestPagesCarryNothingPrivate(t *testing.T) {
	for _, p := range Pages() {
		for _, rule := range private {
			if m := rule.pat.FindString(p.Body); m != "" {
				t.Errorf("docs page %q contains %s (%q); docs are published, so it cannot ship",
					p.Slug, rule.name, m)
			}
		}
	}
}
