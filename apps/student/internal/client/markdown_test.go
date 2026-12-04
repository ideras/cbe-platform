package client

import (
	"strings"
	"testing"
)

// The editor's Markdown view gets the HTML of the instructions' Markdown from the application, which reads nothing and asks no one.
func TestRenderMarkdownUsesTheInstructionsMarkdown(t *testing.T) {
	s := &Service{}
	html, err := s.RenderMarkdown("## Uso\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n[guía](docs/guía.md) <script>x</script>\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<h2 id="uso">Uso</h2>`, "<table>", `<a href="docs/gu%C3%ADa.md">guía</a>`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in %s", want, html)
		}
	}
	if strings.Contains(html, "<script") {
		t.Errorf("raw HTML came through: %s", html)
	}
	if _, err := s.RenderMarkdown("caf\xe9"); err == nil {
		t.Error("a document that is not UTF-8 was rendered")
	}
}
