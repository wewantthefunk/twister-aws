package readme

import (
	"html"
	"regexp"
	"strings"
	"unicode"
)

var (
	headingRE  = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	ulRE       = regexp.MustCompile(`^[-*]\s+(.*)$`)
	olRE       = regexp.MustCompile(`^(\d+)\.\s+(.*)$`)
	hrRE       = regexp.MustCompile(`^(-{3,}|\*{3,}|_{3,})$`)
	tableSepRE = regexp.MustCompile(`^\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$`)
)

// MarkdownToHTML converts a Markdown subset used by the Twister README into HTML.
// It covers ATX headings, paragraphs, fenced code, GFM tables, lists, thematic
// breaks, inline code, emphasis, and links. Text is HTML-escaped.
func MarkdownToHTML(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var b strings.Builder
	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if trimmed == "" {
			i++
			continue
		}

		if strings.HasPrefix(trimmed, "```") {
			lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			i++
			var code []string
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				code = append(code, lines[i])
				i++
			}
			if i < len(lines) {
				i++
			}
			b.WriteString("<pre><code")
			if lang != "" {
				b.WriteString(` class="language-`)
				b.WriteString(html.EscapeString(lang))
				b.WriteString(`"`)
			}
			b.WriteString(">")
			b.WriteString(html.EscapeString(strings.Join(code, "\n")))
			b.WriteString("</code></pre>\n")
			continue
		}

		if hrRE.MatchString(trimmed) {
			b.WriteString("<hr>\n")
			i++
			continue
		}

		if m := headingRE.FindStringSubmatch(trimmed); m != nil {
			level := len(m[1])
			text := strings.TrimSpace(m[2])
			b.WriteString("<h")
			b.WriteByte(byte('0' + level))
			b.WriteString(` id="`)
			b.WriteString(html.EscapeString(headingID(text)))
			b.WriteString(`">`)
			b.WriteString(renderInline(text))
			b.WriteString("</h")
			b.WriteByte(byte('0' + level))
			b.WriteString(">\n")
			i++
			continue
		}

		if isTableStart(lines, i) {
			htmlTable, next := renderTable(lines, i)
			b.WriteString(htmlTable)
			i = next
			continue
		}

		if ulRE.MatchString(trimmed) {
			items, next := collectList(lines, i, ulRE)
			b.WriteString("<ul>\n")
			for _, item := range items {
				b.WriteString("<li>")
				b.WriteString(renderInline(item))
				b.WriteString("</li>\n")
			}
			b.WriteString("</ul>\n")
			i = next
			continue
		}

		if olRE.MatchString(trimmed) {
			items, next := collectOrderedList(lines, i)
			b.WriteString("<ol>\n")
			for _, item := range items {
				b.WriteString("<li>")
				b.WriteString(renderInline(item))
				b.WriteString("</li>\n")
			}
			b.WriteString("</ol>\n")
			i = next
			continue
		}

		var para []string
		for i < len(lines) {
			cur := lines[i]
			curTrim := strings.TrimSpace(cur)
			if curTrim == "" || isBlockStart(lines, i) {
				break
			}
			para = append(para, curTrim)
			i++
		}
		b.WriteString("<p>")
		b.WriteString(renderInline(strings.Join(para, " ")))
		b.WriteString("</p>\n")
	}
	return b.String()
}

func isBlockStart(lines []string, i int) bool {
	trimmed := strings.TrimSpace(lines[i])
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "```") || hrRE.MatchString(trimmed) || headingRE.MatchString(trimmed) {
		return true
	}
	if ulRE.MatchString(trimmed) || olRE.MatchString(trimmed) {
		return true
	}
	return isTableStart(lines, i)
}

func isTableStart(lines []string, i int) bool {
	if i+1 >= len(lines) {
		return false
	}
	row := strings.TrimSpace(lines[i])
	sep := strings.TrimSpace(lines[i+1])
	return strings.Contains(row, "|") && tableSepRE.MatchString(sep)
}

func renderTable(lines []string, i int) (string, int) {
	header := splitTableRow(lines[i])
	i += 2
	var rows [][]string
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || !strings.Contains(trimmed, "|") {
			break
		}
		rows = append(rows, splitTableRow(lines[i]))
		i++
	}
	var b strings.Builder
	b.WriteString("<table>\n<thead><tr>")
	for _, cell := range header {
		b.WriteString("<th>")
		b.WriteString(renderInline(cell))
		b.WriteString("</th>")
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	for _, row := range rows {
		b.WriteString("<tr>")
		for c := 0; c < len(header); c++ {
			cell := ""
			if c < len(row) {
				cell = row[c]
			}
			b.WriteString("<td>")
			b.WriteString(renderInline(cell))
			b.WriteString("</td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody>\n</table>\n")
	return b.String(), i
}

func splitTableRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	parts := strings.Split(s, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func collectList(lines []string, i int, re *regexp.Regexp) ([]string, int) {
	var items []string
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		m := re.FindStringSubmatch(trimmed)
		if m == nil {
			break
		}
		items = append(items, m[1])
		i++
	}
	return items, i
}

func collectOrderedList(lines []string, i int) ([]string, int) {
	var items []string
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		m := olRE.FindStringSubmatch(trimmed)
		if m == nil {
			break
		}
		items = append(items, m[2])
		i++
	}
	return items, i
}

func headingID(text string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(stripInlineMarkup(text)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func stripInlineMarkup(s string) string {
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "*", "")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

func renderInline(s string) string {
	type codeSpan struct {
		text string
	}
	var codes []codeSpan
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '`' {
			end := strings.IndexByte(s[i+1:], '`')
			if end >= 0 {
				codes = append(codes, codeSpan{text: s[i+1 : i+1+end]})
				b.WriteByte(0)
				b.WriteString(itoa(len(codes) - 1))
				b.WriteByte(0)
				i += end + 2
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	escaped := html.EscapeString(b.String())
	escaped = renderLinks(escaped)
	escaped = renderStrong(escaped)
	for i, c := range codes {
		token := "\x00" + itoa(i) + "\x00"
		escaped = strings.ReplaceAll(escaped, token, "<code>"+html.EscapeString(c.text)+"</code>")
	}
	return escaped
}

func renderLinks(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '[' {
			close := strings.IndexByte(s[i+1:], ']')
			if close >= 0 {
				close += i + 1
				if close+1 < len(s) && s[close+1] == '(' {
					end := strings.IndexByte(s[close+2:], ')')
					if end >= 0 {
						end += close + 2
						text := s[i+1 : close]
						href := s[close+2 : end]
						if safeHref(href) {
							b.WriteString(`<a href="`)
							b.WriteString(href)
							b.WriteString(`">`)
							b.WriteString(text)
							b.WriteString("</a>")
							i = end + 1
							continue
						}
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func renderStrong(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if i+1 < len(s) && s[i] == '*' && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "**")
			if end >= 0 {
				inner := s[i+2 : i+2+end]
				b.WriteString("<strong>")
				b.WriteString(inner)
				b.WriteString("</strong>")
				i += end + 4
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func safeHref(href string) bool {
	h := strings.TrimSpace(html.UnescapeString(href))
	if h == "" {
		return false
	}
	lower := strings.ToLower(h)
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "vbscript:") {
		return false
	}
	if strings.ContainsAny(h, "\"'<>") {
		return false
	}
	return true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
