package client

import "exam-platform/shared/examdoc"

// RenderMarkdown turns a Markdown document of the workspace into HTML with the Markdown of the exam's instructions (shared/examdoc),
// for the editor's Markdown view. The page sanitizes the HTML and fetches the pictures it names from the workspace; this reads nothing
// and talks to no one.
func (s *Service) RenderMarkdown(source string) (string, error) {
	return examdoc.RenderDocument([]byte(source))
}
