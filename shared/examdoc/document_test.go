package examdoc

import (
	"strings"
	"testing"
)

func renderDocument(t *testing.T, source string) string {
	t.Helper()
	html, err := RenderDocument([]byte(source))
	if err != nil {
		t.Fatalf("RenderDocument: %v", err)
	}
	return html
}

// A workspace document reads the Markdown of the instructions: tables with their alignment, strikethrough, code with its language.
func TestADocumentReadsTheMarkdownOfTheInstructions(t *testing.T) {
	html := renderDocument(t, "## Tokens\n\n| Token | Regex |\n|:--|--:|\n| `ID` | `[a-z]+` |\n\n~~old~~ **new** *it*\n\n```cpp\nint x;\n```\n\n1. one\n2. two\n\n> quoted\n\n---\n")
	for _, want := range []string{
		`<h2 id="tokens">Tokens</h2>`,
		`<th align="left">Token</th>`, `<th align="right">Regex</th>`, `<td align="left"><code>ID</code></td>`,
		`<del>old</del> <strong>new</strong> <em>it</em>`,
		`<pre><code class="language-cpp">int x;`,
		"<ol>\n<li>one</li>", "<blockquote>\n<p>quoted</p>", "<hr>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
}

// Unlike the instructions, a document keeps its links and its pictures, with their addresses as written; answer fields mean nothing.
func TestADocumentKeepsLinksPicturesAndBraces(t *testing.T) {
	html := renderDocument(t, "See [the guide](docs/guía.md#uso), [below](#uso-del-lexer) and <https://example.org>.\n\n![The automaton](img/dfa.svg \"DFA\")\n\nA {{blank}} is text here.\n")
	for _, want := range []string{
		`<a href="docs/gu%C3%ADa.md#uso">the guide</a>`, `<a href="#uso-del-lexer">below</a>`, `<a href="https://example.org">https://example.org</a>`,
		`<img src="img/dfa.svg" alt="The automaton" title="DFA">`,
		`A {{blank}} is text here.`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
}

// Nothing in a document becomes HTML of its own: raw HTML is left out, and an address that would run something is emptied.
func TestADocumentNeverWritesHTMLOrScriptAddresses(t *testing.T) {
	html := renderDocument(t, "<script>alert(1)</script>\n\nText <img src=x onerror=alert(1)> and <b>bold</b>.\n\n[a](javascript:alert(1)) [b](vbscript:x) [c](file:///etc/passwd) [d](data:text/html,<script>x</script>)\n\n<iframe src=\"https://example.org\"></iframe>\n")
	for _, banned := range []string{"<script", "onerror", "<iframe", "<b>", "javascript:", "vbscript:", "file:", "data:text"} {
		if strings.Contains(html, banned) {
			t.Errorf("%q is in:\n%s", banned, html)
		}
	}
	if !strings.Contains(html, "raw HTML omitted") {
		t.Errorf("raw HTML was not left out:\n%s", html)
	}
}

// Headings get the ids GitHub gives them, accents included, so that links written for GitHub work here too.
func TestHeadingsGetGitHubsIDs(t *testing.T) {
	html := renderDocument(t, "# Introducción\n\n## Uso del *lexer*\n\n## Uso del lexer\n\n### C++ & Python: ¿qué cambia?\n\n## !!!\n\n## Paso_2 - final\n")
	for _, want := range []string{
		`<h1 id="introducción">Introducción</h1>`,
		`<h2 id="uso-del-lexer">Uso del <em>lexer</em></h2>`,
		`<h2 id="uso-del-lexer-1">Uso del lexer</h2>`,
		`<h3 id="c--python-qué-cambia">C++ &amp; Python: ¿qué cambia?</h3>`,
		`<h2 id="section">!!!</h2>`,
		`<h2 id="paso_2---final">Paso_2 - final</h2>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
}

func TestADocumentMustBeUTF8AndNotTooLarge(t *testing.T) {
	if _, err := RenderDocument([]byte("caf\xe9")); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("Latin-1: %v", err)
	}
	if _, err := RenderDocument([]byte(strings.Repeat("x", MaxDocumentBytes+1))); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("too large: %v", err)
	}
	if html, err := RenderDocument([]byte("\xef\xbb\xbf# Título\n")); err != nil || !strings.Contains(html, `<h1 id="título">Título</h1>`) {
		t.Errorf("a byte order mark: %q, %v", html, err)
	}
	if html, err := RenderDocument(nil); err != nil || html != "" {
		t.Errorf("an empty document: %q, %v", html, err)
	}
}
