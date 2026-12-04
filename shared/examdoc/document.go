package examdoc

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// MaxDocumentBytes is the largest Markdown document RenderDocument takes: the largest file the student's editor opens.
const MaxDocumentBytes = 1 << 20

// RenderDocument turns a Markdown document of a student's workspace (a file such as docs/guide.md that the exam's project/ folder
// brought, or one the student wrote) into HTML, for the student application's Markdown view (docs/workspace/student-ide.md). It reads
// the Markdown of the exam's instructions: CommonMark with GitHub's tables and strikethrough. Unlike the instructions, it keeps links,
// and it gives every heading an id as GitHub does ("Uso del lexer" is uso-del-lexer), so that a link to #uso-del-lexer finds it.
//
// Raw HTML is never written (goldmark leaves a comment in its place), nor a link to a javascript:, vbscript:, file: or data:
// address. A picture is an <img> with its address as written: the application reads the file from the workspace. The application
// sanitizes the HTML all the same, since the document is whatever the student's container holds.
func RenderDocument(source []byte) (string, error) {
	if len(source) > MaxDocumentBytes {
		return "", fmt.Errorf("the document is larger than %d KiB", MaxDocumentBytes>>10)
	}
	source = bytes.TrimPrefix(source, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(source) {
		return "", errors.New("the document is not UTF-8 text")
	}
	markdown := goldmark.New(goldmark.WithExtensions(markdownExtensions()...), goldmark.WithParserOptions(parser.WithAutoHeadingID()))
	context := parser.NewContext(parser.WithIDs(&documentIDs{used: map[string]bool{}}))
	document := markdown.Parser().Parse(text.NewReader(source), parser.WithContext(context))
	var out bytes.Buffer
	if err := markdown.Renderer().Render(&out, source, document); err != nil {
		return "", fmt.Errorf("the document could not be rendered: %v", err)
	}
	return out.String(), nil
}

// documentIDs makes the ids of a document's headings the way GitHub does: lower case, letters (with their accents), digits, - and _
// kept, spaces made -, everything else dropped; a repeated one gets -1, -2 and so on.
type documentIDs struct {
	used map[string]bool
}

func (ids *documentIDs) Generate(value []byte, _ ast.NodeKind) []byte {
	var slug strings.Builder
	for _, r := range strings.TrimSpace(string(value)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '-' || r == '_':
			slug.WriteRune(unicode.ToLower(r))
		case unicode.IsSpace(r):
			slug.WriteByte('-')
		}
	}
	base := slug.String()
	if base == "" {
		base = "section"
	}
	id := base
	for n := 1; ids.used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	ids.used[id] = true
	return []byte(id)
}

func (ids *documentIDs) Put(value []byte) { ids.used[string(value)] = true }
