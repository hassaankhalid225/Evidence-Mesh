package publicpages

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A small, strict Markdown renderer for the repository's own methodology documents. It supports
// exactly the subset those documents use and refuses everything else with an error naming the
// line, so a construct it does not know can never be published silently mis-rendered:
//
//   - ATX headings (# to ####), each with a stable id for links;
//   - paragraphs (consecutive lines);
//   - fenced code blocks (```), shown verbatim;
//   - block quotes (> ...), whose content is rendered as blocks;
//   - lists: "- " items, and numbered items "N." or "Na." (the methodology numbers steps 6a, 7a),
//     with continuation lines; no nesting;
//   - GitHub-style pipe tables (header, --- separator, rows; "\|" is a literal pipe in a cell);
//   - inline: `code`, **strong**, *emphasis* and _emphasis_, backslash escapes, <https://...>
//     autolinks, [text](https://...) links, and the tags <sub>, <sup> and <br>.
//
// Raw HTML blocks, HTML comments, setext headings, thematic breaks, nested lists, images and
// reference links are refused. Output is a pure function of the input.

// mdDoc is a rendered document: its HTML body, its first-level title and its headings.
type mdDoc struct {
	Title    string // text of the single # heading
	Body     string // HTML of everything after the # heading
	Headings []mdHeading
}

type mdHeading struct {
	Level int
	ID    string
	Text  string // plain text
}

type mdRenderer struct {
	ids      map[string]int
	headings []mdHeading
	tables   int // numbered for the scrollable regions' accessible names
	pres     int
	title    string
	h1Seen   bool
	// shift adds to every heading level below 1 (used when a document is embedded under another
	// page's heading structure).
	shift int
}

var (
	headingRE  = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	bulletRE   = regexp.MustCompile(`^[-*+]\s+(.*)$`)
	orderedRE  = regexp.MustCompile(`^([0-9]{1,3}[a-z]?)\.\s+(.*)$`)
	tableSepRE = regexp.MustCompile(`^\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{0,}:?\s*\|?\s*$`)
	breakRE    = regexp.MustCompile(`^(\*\s*){3,}$|^(-\s*){3,}$|^(_\s*){3,}$`)
	setextRE   = regexp.MustCompile(`^=+\s*$`)
)

// renderMarkdown renders src. The document must start with exactly one # heading, which becomes
// the page title and is not part of Body.
func renderMarkdown(src string) (*mdDoc, error) {
	r := &mdRenderer{ids: map[string]int{}}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	body, err := r.blocks(lines, 0)
	if err != nil {
		return nil, err
	}
	if !r.h1Seen {
		return nil, fmt.Errorf("markdown: no # title heading")
	}
	return &mdDoc{Title: r.title, Body: body, Headings: r.headings}, nil
}

// blocks renders a sequence of lines; base is the 1-based number of lines[0] in the source, for
// error messages.
func (r *mdRenderer) blocks(lines []string, base int) (string, error) {
	var b strings.Builder
	i := 0
	errAt := func(n int, format string, a ...any) error {
		return fmt.Errorf("markdown line %d: %s", base+n+1, fmt.Sprintf(format, a...))
	}
	for i < len(lines) {
		line := lines[i]
		trim := strings.TrimSpace(line)
		switch {
		case trim == "":
			i++
		case strings.HasPrefix(line, "```"):
			if strings.TrimSpace(strings.TrimPrefix(line, "```")) != "" {
				return "", errAt(i, "fenced code with an info string is not supported")
			}
			j := i + 1
			for j < len(lines) && !strings.HasPrefix(lines[j], "```") {
				j++
			}
			if j == len(lines) {
				return "", errAt(i, "unclosed fenced code block")
			}
			r.pres++
			fmt.Fprintf(&b, "<pre tabindex=\"0\" role=\"region\" aria-label=\"Preformatted block %d\"><code>%s</code></pre>\n",
				r.pres, html.EscapeString(strings.Join(lines[i+1:j], "\n")))
			i = j + 1
		case strings.HasPrefix(line, "#"):
			m := headingRE.FindStringSubmatch(line)
			if m == nil {
				return "", errAt(i, "malformed heading")
			}
			level := len(m[1])
			if level > 4 {
				return "", errAt(i, "heading level %d is not supported", level)
			}
			text, err := r.inline(m[2])
			if err != nil {
				return "", errAt(i, "%v", err)
			}
			plain := plainText(text)
			if level == 1 {
				if r.h1Seen || base != 0 {
					return "", errAt(i, "only one # title heading is allowed, at the top level")
				}
				r.h1Seen, r.title = true, plain
				i++
				continue
			}
			if !r.h1Seen && base == 0 {
				return "", errAt(i, "the document must start with its # title heading")
			}
			id := r.uniqueID(plain)
			r.headings = append(r.headings, mdHeading{Level: level, ID: id, Text: plain})
			fmt.Fprintf(&b, "<h%d id=\"%s\">%s</h%d>\n", level+r.shift, id, text, level+r.shift)
			i++
		case strings.HasPrefix(trim, "<"):
			if !strings.HasPrefix(trim, "<https://") {
				return "", errAt(i, "raw HTML blocks and comments are not supported")
			}
			fallthrough
		default:
			if !r.h1Seen && base == 0 {
				return "", errAt(i, "the document must start with its # title heading")
			}
			if breakRE.MatchString(trim) {
				return "", errAt(i, "thematic breaks are not supported")
			}
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				return "", errAt(i, "indented text outside a list is not supported")
			}
			switch {
			case strings.HasPrefix(line, ">"):
				j := i
				var inner []string
				for j < len(lines) && strings.HasPrefix(lines[j], ">") {
					inner = append(inner, strings.TrimPrefix(strings.TrimPrefix(lines[j], ">"), " "))
					j++
				}
				h, err := r.blocks(inner, base+i)
				if err != nil {
					return "", err
				}
				b.WriteString("<blockquote>\n" + h + "</blockquote>\n")
				i = j
			case strings.HasPrefix(line, "|"):
				j := i
				for j < len(lines) && strings.HasPrefix(lines[j], "|") {
					j++
				}
				h, err := r.table(lines[i:j])
				if err != nil {
					return "", errAt(i, "%v", err)
				}
				b.WriteString(h)
				i = j
			case bulletRE.MatchString(line) || orderedRE.MatchString(line):
				h, n, err := r.list(lines[i:], base+i)
				if err != nil {
					return "", err
				}
				b.WriteString(h)
				i += n
			default:
				j := i
				var para []string
				for j < len(lines) && strings.TrimSpace(lines[j]) != "" && !startsBlock(lines[j]) {
					if setextRE.MatchString(lines[j]) || (j > i && breakRE.MatchString(strings.TrimSpace(lines[j]))) {
						return "", errAt(j, "setext headings and thematic breaks are not supported")
					}
					para = append(para, strings.TrimSpace(lines[j]))
					j++
				}
				h, err := r.inline(strings.Join(para, "\n"))
				if err != nil {
					return "", errAt(i, "%v", err)
				}
				b.WriteString("<p>" + h + "</p>\n")
				i = j
			}
		}
	}
	return b.String(), nil
}

// startsBlock reports whether line starts a block that interrupts a paragraph.
func startsBlock(line string) bool {
	return strings.HasPrefix(line, "#") || strings.HasPrefix(line, "```") || strings.HasPrefix(line, ">") ||
		strings.HasPrefix(line, "|") || bulletRE.MatchString(line) || orderedRE.MatchString(line)
}

// list renders the list starting at lines[0] and returns the number of lines it used. Items of
// one list all use the same marker type. Continuation lines are indented or lazy (unindented
// text that does not start another block). A blank line ends the list.
func (r *mdRenderer) list(lines []string, base int) (string, int, error) {
	ordered := orderedRE.MatchString(lines[0])
	type item struct {
		marker string
		text   []string
	}
	var items []item
	i := 0
	for i < len(lines) {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			// A blank line followed by indented text would be a second paragraph in the item.
			if i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) && strings.TrimSpace(lines[i+1]) != "" {
				return "", 0, fmt.Errorf("markdown line %d: list items with several paragraphs are not supported", base+i+2)
			}
			break
		}
		if m := orderedRE.FindStringSubmatch(line); m != nil {
			if !ordered {
				break
			}
			items = append(items, item{marker: m[1], text: []string{m[2]}})
		} else if m := bulletRE.FindStringSubmatch(line); m != nil {
			if ordered {
				break
			}
			items = append(items, item{text: []string{m[1]}})
		} else {
			t := strings.TrimSpace(line)
			if bulletRE.MatchString(t) || orderedRE.MatchString(t) {
				return "", 0, fmt.Errorf("markdown line %d: nested lists are not supported", base+i+1)
			}
			if !strings.HasPrefix(line, " ") && startsBlock(line) {
				break
			}
			items[len(items)-1].text = append(items[len(items)-1].text, t)
		}
		i++
	}
	var b strings.Builder
	if ordered {
		b.WriteString("<ol class=\"steps\">\n")
	} else {
		b.WriteString("<ul>\n")
	}
	for _, it := range items {
		h, err := r.inline(strings.Join(it.text, "\n"))
		if err != nil {
			return "", 0, fmt.Errorf("markdown line %d: %w", base+1, err)
		}
		if ordered {
			fmt.Fprintf(&b, "<li><span class=\"marker\">%s.</span> %s</li>\n", it.marker, h)
		} else {
			fmt.Fprintf(&b, "<li>%s</li>\n", h)
		}
	}
	if ordered {
		b.WriteString("</ol>\n")
	} else {
		b.WriteString("</ul>\n")
	}
	return b.String(), i, nil
}

// splitRow splits a table row on pipes that are not escaped, and unescapes "\|" in each cell
// (as GitHub-flavoured Markdown does, also inside code spans).
func splitRow(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(row); i++ {
		if row[i] == '\\' && i+1 < len(row) && row[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if row[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(row[i])
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

func (r *mdRenderer) table(rows []string) (string, error) {
	if len(rows) < 2 || !tableSepRE.MatchString(rows[1]) {
		return "", fmt.Errorf("a table needs a header row and a --- separator row")
	}
	head := splitRow(rows[0])
	if n := len(splitRow(rows[1])); n != len(head) {
		return "", fmt.Errorf("the separator row has %d cells, the header %d", n, len(head))
	}
	r.tables++
	var b strings.Builder
	fmt.Fprintf(&b, "<div class=\"table-wrap\" tabindex=\"0\" role=\"region\" aria-label=\"Table %d\">\n<table>\n<thead><tr>", r.tables)
	for _, c := range head {
		h, err := r.inline(c)
		if err != nil {
			return "", err
		}
		b.WriteString("<th scope=\"col\">" + h + "</th>")
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	for k, row := range rows[2:] {
		cells := splitRow(row)
		if len(cells) != len(head) {
			return "", fmt.Errorf("table row %d has %d cells, the header %d", k+1, len(cells), len(head))
		}
		b.WriteString("<tr>")
		for _, c := range cells {
			h, err := r.inline(c)
			if err != nil {
				return "", err
			}
			b.WriteString("<td>" + h + "</td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody>\n</table>\n</div>\n")
	return b.String(), nil
}

// uniqueID turns heading text into an id: lower-case letters and digits joined by '-', with
// "-2", "-3", ... for repeats.
func (r *mdRenderer) uniqueID(text string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(text) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(c)
			dash = false
		} else {
			dash = true
		}
	}
	id := b.String()
	if id == "" {
		id = "section"
	}
	r.ids[id]++
	if n := r.ids[id]; n > 1 {
		id += "-" + strconv.Itoa(n)
	}
	return id
}

var (
	tagRE       = regexp.MustCompile(`^<(/?)(sub|sup|br)>`)
	autolinkRE  = regexp.MustCompile(`^<(https://[^\s<>]+)>`)
	linkRE      = regexp.MustCompile(`^\[([^\]\n]+)\]\((https://[^\s()]+)\)`)
	otherLinkRE = regexp.MustCompile(`^\[[^\]\n]*\][(\[]`)
	stripRE     = regexp.MustCompile(`<[^>]*>`)
)

// plainText strips the tags of rendered inline HTML and unescapes entities.
func plainText(h string) string { return html.UnescapeString(stripRE.ReplaceAllString(h, "")) }

// inline renders inline Markdown. Emphasis delimiters must balance and nest properly.
func (r *mdRenderer) inline(s string) (string, error) {
	var pieces []string
	var stack []mdOpen
	text := func(t string) { pieces = append(pieces, html.EscapeString(t)) }
	runeAt := func(i int) rune {
		if i < 0 || i >= len(s) {
			return ' '
		}
		c, _ := utf8.DecodeRuneInString(s[i:])
		return c
	}
	runeBefore := func(i int) rune {
		if i <= 0 {
			return ' '
		}
		c, _ := utf8.DecodeLastRuneInString(s[:i])
		return c
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_{}[]()#+-.!|<>\"'", s[i+1]) >= 0:
			text(s[i+1 : i+2])
			i += 2
		case c == '`':
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				return "", fmt.Errorf("unclosed code span in %q", s)
			}
			code := strings.ReplaceAll(s[i+1:i+1+j], "\n", " ")
			pieces = append(pieces, "<code>"+html.EscapeString(code)+"</code>")
			i += j + 2
		case c == '<':
			if m := tagRE.FindStringSubmatch(s[i:]); m != nil {
				pieces = append(pieces, m[0])
				i += len(m[0])
			} else if m := autolinkRE.FindStringSubmatch(s[i:]); m != nil {
				u := html.EscapeString(m[1])
				pieces = append(pieces, `<a href="`+u+`" rel="noopener noreferrer">`+u+`</a>`)
				i += len(m[0])
			} else {
				text("<")
				i++
			}
		case c == '[':
			m := linkRE.FindStringSubmatch(s[i:])
			if m == nil {
				if otherLinkRE.MatchString(s[i:]) {
					return "", fmt.Errorf("only [text](https://...) links are supported in %q", s)
				}
				text("[")
				i++
				continue
			}
			inner, err := r.inline(m[1])
			if err != nil {
				return "", err
			}
			pieces = append(pieces, `<a href="`+html.EscapeString(m[2])+`" rel="noopener noreferrer">`+inner+`</a>`)
			i += len(m[0])
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			return "", fmt.Errorf("images are not supported in %q", s)
		case c == '*' || c == '_':
			d := string(c)
			if c == '*' && i+1 < len(s) && s[i+1] == '*' {
				d = "**"
			}
			before, after := runeBefore(i), runeAt(i+len(d))
			// "_" does not open after or close before a letter or digit (SEED_INCOMPLETE).
			canClose := !unicode.IsSpace(before) && (c != '_' || !isAlnum(after))
			canOpen := !unicode.IsSpace(after) && (c != '_' || !isAlnum(before))
			switch {
			case canClose && len(stack) > 0 && stack[len(stack)-1].delim == d:
				o := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				tag := "em"
				if d == "**" {
					tag = "strong"
				}
				pieces[o.piece] = "<" + tag + ">"
				pieces = append(pieces, "</"+tag+">")
			case canClose && containsDelim(stack, d):
				return "", fmt.Errorf("emphasis %q closes across another one in %q", d, s)
			case canOpen:
				stack = append(stack, mdOpen{d, len(pieces)})
				pieces = append(pieces, "") // filled in when it closes
			default:
				text(d)
			}
			i += len(d)
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			text(s[i : i+size])
			i += size
		}
	}
	if len(stack) > 0 {
		return "", fmt.Errorf("unclosed emphasis %q in %q", stack[len(stack)-1].delim, s)
	}
	return strings.Join(pieces, ""), nil
}

// mdOpen is an emphasis delimiter waiting for its closer; piece is its placeholder in the output.
type mdOpen struct {
	delim string
	piece int
}

func containsDelim(stack []mdOpen, d string) bool {
	for _, o := range stack {
		if o.delim == d {
			return true
		}
	}
	return false
}

func isAlnum(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }
