package examimage

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	svgNamespace = "http://www.w3.org/2000/svg"
	// maxSVGDepth keeps a pathological file from nesting a webview's renderer into the ground; real drawings stay far below it.
	maxSVGDepth = 100
)

// forbiddenElements can run code, load something or animate. An SVG shown in an <img> cannot do any of that, so this is a second
// line of defense that also refuses files that are clearly not a plain figure.
var forbiddenElements = map[string]bool{
	"script": true, "foreignobject": true, "iframe": true, "object": true, "embed": true, "audio": true, "video": true,
	"animate": true, "animatemotion": true, "animatetransform": true, "set": true,
}

// cssURL finds url( in a style or attribute value; its argument may only be a #fragment.
var cssURL = regexp.MustCompile(`(?i)url\(\s*["']?\s*([^)"']*)`)

// validateSVG checks that data is a well-formed SVG document and holds nothing that could run or load. It accepts what
// Graphviz and Inkscape write: an XML declaration, comments, a plain DOCTYPE, and namespaces and attributes of other tools.
func validateSVG(data []byte) error {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	var check svgCheck
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("the SVG is not well-formed UTF-8 XML: %v", err)
		}
		if err := check.token(token); err != nil {
			return err
		}
	}
	if check.roots == 0 {
		return errors.New("the SVG has no <svg> root element")
	}
	return nil
}

// svgCheck is what validateSVG knows while it reads an SVG: how deep the reading is, how many root elements it has met, how many
// <style> elements are open, and the text of the outermost one so far.
type svgCheck struct {
	style                strings.Builder
	depth, roots, styles int
}

// token checks one token of the SVG.
func (c *svgCheck) token(token xml.Token) error {
	switch token := token.(type) {
	case xml.StartElement:
		return c.start(token)
	case xml.EndElement:
		return c.end(token)
	case xml.CharData:
		if c.styles > 0 {
			c.style.Write(token)
		} else if c.depth == 0 && len(bytes.TrimSpace(token)) > 0 {
			return errors.New("the SVG has text outside its root element")
		}
	case xml.Directive:
		return checkDirective(token)
	case xml.ProcInst:
		if strings.EqualFold(token.Target, "xml-stylesheet") {
			return errors.New("the SVG links a style sheet, which is not allowed")
		}
	}
	return nil
}

// start checks an element as it opens: the root must be the one <svg>, the nesting stays shallow, and neither the element nor
// its attributes may run or load anything.
func (c *svgCheck) start(token xml.StartElement) error {
	c.depth++
	if c.depth == 1 {
		if c.roots++; c.roots > 1 {
			return errors.New("the SVG has more than one root element")
		}
		if token.Name.Local != "svg" || token.Name.Space != svgNamespace {
			return fmt.Errorf("the root element must be <svg xmlns=%q>", svgNamespace)
		}
	}
	if c.depth > maxSVGDepth {
		return fmt.Errorf("the SVG nests elements more than %d levels deep", maxSVGDepth)
	}
	if forbiddenElements[strings.ToLower(token.Name.Local)] {
		return fmt.Errorf("the SVG has a <%s> element, which is not allowed", token.Name.Local)
	}
	if strings.EqualFold(token.Name.Local, "style") {
		c.styles++
	}
	for _, attribute := range token.Attr {
		if err := checkAttribute(attribute); err != nil {
			return err
		}
	}
	return nil
}

// end closes an element; the end of the outermost <style> checks the CSS it held.
func (c *svgCheck) end(token xml.EndElement) error {
	c.depth--
	if !strings.EqualFold(token.Name.Local, "style") {
		return nil
	}
	if c.styles--; c.styles == 0 {
		if err := checkCSS(c.style.String(), "a <style> element"); err != nil {
			return err
		}
		c.style.Reset()
	}
	return nil
}

func checkAttribute(attribute xml.Attr) error {
	name := attribute.Name.Local
	switch {
	case strings.HasPrefix(strings.ToLower(name), "on"):
		return fmt.Errorf("the SVG has an event handler (%s), which is not allowed", name)
	case strings.EqualFold(name, "href") && !strings.HasPrefix(strings.TrimSpace(attribute.Value), "#"):
		return fmt.Errorf("the SVG has a reference to something outside itself (%s=%q); only #references to its own elements are allowed, so a picture embedded in an SVG must be exported as its own PNG", name, abbreviate(attribute.Value))
	}
	return checkCSS(attribute.Value, "the "+name+" attribute")
}

// checkCSS refuses @import and any url() that does not point at a #fragment of the same document.
func checkCSS(css, where string) error {
	if strings.Contains(strings.ToLower(css), "@import") {
		return fmt.Errorf("%s of the SVG uses @import, which is not allowed", where)
	}
	for _, match := range cssURL.FindAllStringSubmatch(css, -1) {
		if !strings.HasPrefix(strings.TrimSpace(match[1]), "#") {
			return fmt.Errorf("%s of the SVG uses url(%s), which is not allowed; only url(#id) is", where, abbreviate(match[1]))
		}
	}
	return nil
}

// checkDirective accepts a plain <!DOCTYPE svg PUBLIC …> and refuses an internal subset, where entities are declared.
func checkDirective(directive xml.Directive) error {
	quote := byte(0)
	for _, c := range directive {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			return errors.New("the SVG declares entities or other definitions in its DOCTYPE, which is not allowed")
		}
	}
	if bytes.Contains(bytes.ToUpper(directive), []byte("<!ENTITY")) {
		return errors.New("the SVG declares entities, which is not allowed")
	}
	return nil
}

func abbreviate(value string) string {
	value = strings.TrimSpace(value)
	if runes := []rune(value); len(runes) > 40 {
		return string(runes[:40]) + "…"
	}
	return value
}
