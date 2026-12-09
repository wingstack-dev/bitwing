package docs

import (
	"html"
	"html/template"
	"strings"
)

// HTML renders the page body to HTML. All text is escaped; only the tags this
// method emits are trusted. It covers ATX headings, blank-line paragraphs, `-`
// and `*` bullets, `1.` numbered lists, fenced code, pipe tables, HTML comment
// lines, and the inline set (`code`, **bold**, [text](href)).
//
// Unhandled block syntax fails loudly rather than degrading: a nested bullet
// folds into the item above it, an unimplemented table arrives as one paragraph
// of pipes. Tests gate the shipped pages to the subset above, so a page wanting
// more markup needs the renderer to grow first.
func (p Page) HTML() template.HTML {
	var r renderer
	return r.run(p.Body)
}

type renderer struct {
	b strings.Builder

	para  []string
	item  []string
	table []string

	inUL, inOL, inCode, inComment bool
}

// run walks the page once, emitting each block as it closes. A line that is
// neither blank nor a block opener continues whatever is open, because read as
// a paragraph it would split an open list item and put a <p> inside the list.
func (r *renderer) run(md string) template.HTML {
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)

		if r.inComment {
			if strings.Contains(trimmed, "-->") {
				r.inComment = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") {
			r.flushBlocks()
			if r.inCode {
				r.b.WriteString("</code></pre>\n")
				r.inCode = false
			} else {
				r.b.WriteString("<pre><code>")
				r.inCode = true
			}
			continue
		}
		if r.inCode {
			r.b.WriteString(html.EscapeString(line))
			r.b.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(trimmed, "<!--") {
			r.flushBlocks()
			if !strings.Contains(trimmed, "-->") {
				r.inComment = true
			}
			continue
		}
		if strings.HasPrefix(trimmed, "|") {
			r.flushParagraph()
			r.closeLists()
			r.table = append(r.table, trimmed)
			continue
		}
		r.flushTable()

		switch {
		case trimmed == "":
			r.flushParagraph()
			r.closeLists()
		case strings.HasPrefix(trimmed, "#"):
			r.heading(trimmed)
		case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			r.bullet(trimmed[2:], false)
		case orderedMarker(trimmed) > 0:
			r.bullet(trimmed[orderedMarker(trimmed):], true)
		default:
			if r.inUL || r.inOL {
				r.item = append(r.item, trimmed)
			} else {
				r.para = append(r.para, trimmed)
			}
		}
	}
	r.flushBlocks()
	if r.inCode {
		r.b.WriteString("</code></pre>\n")
	}
	return template.HTML(r.b.String())
}

// heading writes an ATX heading, capping at h4 so a deeply nested page cannot
// emit tags the stylesheet has no rule for.
func (r *renderer) heading(trimmed string) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level >= len(trimmed) || trimmed[level] != ' ' {
		if r.inUL || r.inOL {
			r.item = append(r.item, trimmed)
		} else {
			r.para = append(r.para, trimmed)
		}
		return
	}
	r.flushParagraph()
	r.closeLists()
	text := strings.TrimSpace(trimmed[level:])
	if level > 4 {
		level = 4
	}
	tag := "h" + string(rune('0'+level))
	r.b.WriteString("<" + tag + ">" + renderInline(text) + "</" + tag + ">\n")
}

func (r *renderer) bullet(text string, ordered bool) {
	r.flushParagraph()
	r.flushItem()
	if ordered && !r.inOL {
		r.closeLists()
		r.b.WriteString("<ol>\n")
		r.inOL = true
	}
	if !ordered && !r.inUL {
		r.closeLists()
		r.b.WriteString("<ul>\n")
		r.inUL = true
	}
	r.item = append(r.item, strings.TrimSpace(text))
}

// orderedMarker returns the length of a leading `12. ` marker, or 0.
func orderedMarker(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i+1 >= len(s) || s[i] != '.' || s[i+1] != ' ' {
		return 0
	}
	return i + 2
}

func (r *renderer) flushBlocks() {
	r.flushParagraph()
	r.closeLists()
	r.flushTable()
}

func (r *renderer) flushParagraph() {
	if len(r.para) == 0 {
		return
	}
	r.b.WriteString("<p>" + renderInline(strings.Join(r.para, " ")) + "</p>\n")
	r.para = r.para[:0]
}

func (r *renderer) flushItem() {
	if len(r.item) == 0 {
		return
	}
	r.b.WriteString("<li>" + renderInline(strings.Join(r.item, " ")) + "</li>\n")
	r.item = r.item[:0]
}

func (r *renderer) closeLists() {
	r.flushItem()
	if r.inUL {
		r.b.WriteString("</ul>\n")
		r.inUL = false
	}
	if r.inOL {
		r.b.WriteString("</ol>\n")
		r.inOL = false
	}
}

// flushTable renders the collected pipe rows. A second row of dashes and colons
// marks the first as a header; without it every row is data, so a table missing
// its separator still renders as a table.
func (r *renderer) flushTable() {
	if len(r.table) == 0 {
		return
	}
	rows := r.table
	r.table = nil

	header := len(rows) > 1 && isTableSeparator(rows[1])
	r.b.WriteString("<table>\n")
	for i, row := range rows {
		if header && i == 1 {
			continue
		}
		cell := "td"
		if header && i == 0 {
			cell = "th"
		}
		r.b.WriteString("<tr>")
		for _, c := range tableCells(row) {
			r.b.WriteString("<" + cell + ">" + renderInline(c) + "</" + cell + ">")
		}
		r.b.WriteString("</tr>\n")
	}
	r.b.WriteString("</table>\n")
}

func isTableSeparator(row string) bool {
	cells := tableCells(row)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if c == "" || strings.Trim(c, "-: ") != "" {
			return false
		}
	}
	return true
}

// tableCells splits a pipe row into its cells, dropping the empty cells the
// leading and trailing pipes produce.
func tableCells(row string) []string {
	parts := strings.Split(strings.TrimSpace(row), "|")
	if len(parts) > 0 && strings.TrimSpace(parts[0]) == "" {
		parts = parts[1:]
	}
	if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == "" {
		parts = parts[:len(parts)-1]
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

// renderInline escapes text, then applies `code`, **bold**, and [text](url).
// Order matters: escape first so no source character can forge a tag, and
// handle inline code before bold so a ** inside backticks stays literal.
func renderInline(s string) string {
	s = html.EscapeString(s)
	s = replaceDelimited(s, "`", "<code>", "</code>")
	s = replaceDelimited(s, "**", "<strong>", "</strong>")
	return renderLinks(s)
}

// replaceDelimited wraps each run between paired delimiters, leaving an unpaired
// trailing delimiter as literal text.
func replaceDelimited(s, delim, open, closing string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, delim)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		j := strings.Index(s[i+len(delim):], delim)
		if j < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(open + s[i+len(delim):i+len(delim)+j] + closing)
		s = s[i+len(delim)+j+len(delim):]
	}
}

// renderLinks turns [text](href) into an anchor, dropping the anchor for any
// href safeHref rejects so the text still reads.
func renderLinks(s string) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(s, '[')
		if open < 0 {
			b.WriteString(s)
			return b.String()
		}
		closeIdx := strings.IndexByte(s[open:], ']')
		if closeIdx < 0 || open+closeIdx+1 >= len(s) || s[open+closeIdx+1] != '(' {
			b.WriteString(s[:open+1])
			s = s[open+1:]
			continue
		}
		closeIdx += open
		paren := strings.IndexByte(s[closeIdx:], ')')
		if paren < 0 {
			b.WriteString(s[:closeIdx+1])
			s = s[closeIdx+1:]
			continue
		}
		paren += closeIdx
		text, href := s[open+1:closeIdx], s[closeIdx+2:paren]
		b.WriteString(s[:open])
		if safeHref(href) {
			b.WriteString(`<a href="` + href + `">` + text + `</a>`)
		} else {
			b.WriteString(text)
		}
		s = s[paren+1:]
	}
}

// safeHref allows only site-local and http(s) links. href is already
// HTML-escaped by renderInline, so it cannot carry a quote to break out of the
// attribute; this bars the dangerous schemes on top of that.
func safeHref(href string) bool {
	href = normalizedHref(href)
	// safety: two leading slashes start an authority, so the browser lands
	// offsite on a target the leading-slash test alone reads as site-local.
	if strings.HasPrefix(href, "//") {
		return false
	}
	return strings.HasPrefix(href, "/") ||
		strings.HasPrefix(href, "https://") ||
		strings.HasPrefix(href, "http://")
}

// normalizedHref rewrites an href into the form a WHATWG URL parser reads
// before deciding where the target points, collapsing every spelling of an
// offsite authority -- //host, /\host, either with leading space or a tab --
// onto the one leading //.
func normalizedHref(href string) string {
	href = strings.TrimFunc(href, func(r rune) bool { return r <= ' ' })
	href = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(href)
	return strings.ReplaceAll(href, `\`, "/")
}
