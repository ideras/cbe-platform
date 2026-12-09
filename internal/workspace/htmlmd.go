package workspace

import (
	"html"
	"strconv"
	"strings"
)

// markdownOf turns the HTML of an exam's instructions and TODO items, which the compiler wrote (paragraphs, emphasis, code, lists,
// headings, tables, quotes), back into Markdown for the report. It reads only what the compiler writes; anything else loses its tags
// and keeps its text.
func markdownOf(source string) string {
	c := converter{}
	c.run(source)
	return strings.TrimSpace(c.blocks()) + "\n"
}

type converter struct {
	out      strings.Builder
	line     strings.Builder
	lists    []list
	pre      bool
	language string
	quote    int
	table    [][]string
	row      []string
	cell     strings.Builder
	inCell   bool
	header   bool
}

type list struct {
	ordered bool
	number  int
}

func (c *converter) blocks() string {
	c.flushLine()
	return c.out.String()
}

func (c *converter) write(text string) {
	if c.inCell {
		c.cell.WriteString(text)
		return
	}
	c.line.WriteString(text)
}

func (c *converter) flushLine() {
	text := c.line.String()
	c.line.Reset()
	if strings.TrimSpace(text) == "" {
		return
	}
	prefix := strings.Repeat("> ", c.quote)
	for _, line := range strings.Split(strings.TrimRight(text, "\n "), "\n") {
		c.out.WriteString(prefix + line + "\n")
	}
}

func (c *converter) blank() {
	c.flushLine()
	if s := c.out.String(); s != "" && !strings.HasSuffix(s, "\n\n") {
		c.out.WriteString("\n")
	}
}

func (c *converter) run(source string) {
	for len(source) > 0 {
		open := strings.IndexByte(source, '<')
		if open < 0 {
			c.text(source)
			return
		}
		c.text(source[:open])
		end := strings.IndexByte(source[open:], '>')
		if end < 0 {
			c.text(source[open:])
			return
		}
		c.tag(source[open+1 : open+end])
		source = source[open+end+1:]
	}
}

func (c *converter) text(raw string) {
	if raw == "" {
		return
	}
	text := html.UnescapeString(raw)
	if !c.pre {
		text = strings.Join(strings.Fields(text), " ")
		if text == "" {
			if strings.ContainsAny(raw, " \n\t") {
				c.write(" ")
			}
			return
		}
		if strings.ContainsAny(raw[:1], " \n\t") {
			text = " " + text
		}
		if strings.ContainsAny(raw[len(raw)-1:], " \n\t") {
			text += " "
		}
	}
	c.write(text)
}

func (c *converter) tag(raw string) {
	closing := strings.HasPrefix(raw, "/")
	raw = strings.TrimPrefix(strings.TrimSuffix(raw, "/"), "/")
	name, attributes, _ := strings.Cut(strings.TrimSpace(raw), " ")
	name = strings.ToLower(name)
	switch name {
	case "p", "div":
		c.blank()
	case "br":
		c.write("  \n")
	case "hr":
		c.blank()
		c.out.WriteString("---\n\n")
	case "strong", "b":
		c.write("**")
	case "em", "i":
		c.write("*")
	case "code":
		c.codeTag(closing, attributes)
	case "pre":
		c.preTag(closing)
	case "ul", "ol":
		c.listTag(name == "ol", closing)
	case "li":
		c.itemTag(closing)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		c.headingTag(int(name[1]-'0'), closing)
	case "blockquote":
		c.quoteTag(closing)
	case "table":
		c.tableTag(closing)
	case "tr":
		c.rowTag(closing)
	case "th", "td":
		c.cellTag(name == "th", closing)
	case "img":
		c.pictureTag(attributes)
	}
}

// codeTag is a backtick of inline code, or, inside a code block, the language the block's class names.
func (c *converter) codeTag(closing bool, attributes string) {
	if !c.pre {
		c.write("`")
	} else if !closing && strings.Contains(attributes, "language-") {
		rest := attributes[strings.Index(attributes, "language-")+len("language-"):]
		c.language = strings.Trim(strings.FieldsFunc(rest, func(r rune) bool { return r == '"' || r == '\'' || r == ' ' })[0], `"'`)
	}
}

// preTag starts a code block, or writes the block it ends as a fenced one, quoted as deep as it is.
func (c *converter) preTag(closing bool) {
	if !closing {
		c.blank()
		c.pre = true
		return
	}
	c.pre = false
	code := strings.TrimRight(c.line.String(), "\n")
	c.line.Reset()
	prefix := strings.Repeat("> ", c.quote)
	c.out.WriteString(prefix + "```" + c.language + "\n")
	for _, line := range strings.Split(code, "\n") {
		c.out.WriteString(prefix + line + "\n")
	}
	c.out.WriteString(prefix + "```\n\n")
	c.language = ""
}

// listTag starts a list inside the lists it is in, or ends one; a blank line follows the outermost.
func (c *converter) listTag(ordered, closing bool) {
	c.flushLine()
	if !closing {
		c.lists = append(c.lists, list{ordered: ordered})
		return
	}
	if len(c.lists) > 0 {
		c.lists = c.lists[:len(c.lists)-1]
	}
	if len(c.lists) == 0 {
		c.blank()
	}
}

// itemTag starts a list item with its marker, indented by how deep the list is.
func (c *converter) itemTag(closing bool) {
	c.flushLine()
	if closing || len(c.lists) == 0 {
		return
	}
	top := &c.lists[len(c.lists)-1]
	marker := "- "
	if top.ordered {
		top.number++
		marker = strconv.Itoa(top.number) + ". "
	}
	c.line.WriteString(strings.Repeat("  ", len(c.lists)-1) + marker)
}

// headingTag starts a heading of the level, or ends one.
func (c *converter) headingTag(level int, closing bool) {
	c.blank()
	if !closing {
		c.line.WriteString(strings.Repeat("#", level) + " ")
	} else {
		c.blank()
	}
}

// quoteTag starts a quote, or ends one.
func (c *converter) quoteTag(closing bool) {
	c.blank()
	if closing && c.quote > 0 {
		c.quote--
	} else if !closing {
		c.quote++
	}
}

func (c *converter) tableTag(closing bool) {
	if closing {
		c.flushTable()
		return
	}
	c.blank()
	c.table = nil
}

func (c *converter) rowTag(closing bool) {
	if closing {
		c.table = append(c.table, c.row)
	} else {
		c.row = nil
	}
}

// cellTag starts a cell, or ends one and adds its text to the row, with its bars escaped.
func (c *converter) cellTag(header, closing bool) {
	if closing {
		c.row = append(c.row, strings.TrimSpace(strings.ReplaceAll(c.cell.String(), "|", `\|`)))
		c.inCell = false
		return
	}
	c.cell.Reset()
	c.inCell = true
	c.header = header
}

// pictureTag writes a picture as its alternative text.
func (c *converter) pictureTag(attributes string) {
	if i := strings.Index(attributes, `alt="`); i >= 0 {
		alt := attributes[i+5:]
		c.write("[picture: " + html.UnescapeString(alt[:strings.IndexByte(alt, '"')]) + "]")
	}
}

func (c *converter) flushTable() {
	if len(c.table) == 0 {
		return
	}
	width := 0
	for _, row := range c.table {
		width = max(width, len(row))
	}
	for i, row := range c.table {
		for len(row) < width {
			row = append(row, "")
		}
		c.out.WriteString("| " + strings.Join(row, " | ") + " |\n")
		if i == 0 {
			c.out.WriteString("|" + strings.Repeat(" --- |", width) + "\n")
		}
	}
	c.out.WriteString("\n")
	c.table = nil
}
