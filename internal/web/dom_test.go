package web

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// A document is the part of a page the tests compare: what the shell shows
// around the page and the content of its main element.
type document struct {
	title     string
	bodyClass string
	main      *html.Node
}

// parseDocument parses a complete HTML page.
func parseDocument(page string) (document, error) {
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return document{}, err
	}
	var doc document
	if title := findFirst(root, func(n *html.Node) bool { return isElement(n, "title") }); title != nil {
		doc.title = textOf(title)
	}
	body := findFirst(root, func(n *html.Node) bool { return isElement(n, "body") })
	if body == nil {
		return document{}, fmt.Errorf("page has no body")
	}
	doc.bodyClass = attribute(body, "class")
	doc.main = findFirst(body, func(n *html.Node) bool { return isElement(n, "main") })
	if doc.main == nil {
		return document{}, fmt.Errorf("page has no main element")
	}
	return doc, nil
}

func isElement(n *html.Node, tag string) bool {
	return n.Type == html.ElementNode && n.Data == tag
}

func attribute(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func hasAttribute(n *html.Node, name string) bool {
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == name })
}

func setAttribute(n *html.Node, name, value string) {
	for i := range n.Attr {
		if n.Attr[i].Key == name {
			n.Attr[i].Val = value
		}
	}
}

func hasClass(n *html.Node, class string) bool {
	return n.Type == html.ElementNode && slices.Contains(strings.Fields(attribute(n, "class")), class)
}

// findAll returns the nodes below root, root included, that match.
func findAll(root *html.Node, match func(*html.Node) bool) []*html.Node {
	var found []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if match(n) {
			found = append(found, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

func findFirst(root *html.Node, match func(*html.Node) bool) *html.Node {
	if found := findAll(root, match); len(found) > 0 {
		return found[0]
	}
	return nil
}

// textOf returns the text below n with whitespace collapsed.
func textOf(n *html.Node) string {
	var b strings.Builder
	for _, t := range findAll(n, func(n *html.Node) bool { return n.Type == html.TextNode }) {
		b.WriteString(t.Data)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// setText replaces the children of n with one text node.
func setText(n *html.Node, text string) {
	for n.FirstChild != nil {
		n.RemoveChild(n.FirstChild)
	}
	n.AppendChild(&html.Node{Type: html.TextNode, Data: text})
}

func remove(nodes []*html.Node) {
	for _, n := range nodes {
		if n.Parent != nil {
			n.Parent.RemoveChild(n)
		}
	}
}

// backupName matches the name of a private backup, which ends in random
// characters.
var backupName = regexp.MustCompile(`(backup-\d{8}T\d{12}Z)-[0-9a-f]{12}(\.json)`)

// summarize shortens a body for a failure message.
func summarize(body string) string {
	if doc, err := parseDocument(body); err == nil {
		body = strings.Join(outline(doc.main), "\n")
	}
	const limit = 1500
	if len(body) > limit {
		return body[:limit] + " …"
	}
	return body
}

// outline renders the tree below n as indented lines: elements with their
// attributes in alphabetical order, text with whitespace collapsed. Two pages
// with the same outline look and behave the same.
func outline(n *html.Node) []string {
	var lines []string
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		indent := strings.Repeat("  ", depth)
		if n.Type == html.ElementNode {
			attrs := slices.Clone(n.Attr)
			slices.SortFunc(attrs, func(a, b html.Attribute) int { return strings.Compare(a.Key, b.Key) })
			var b strings.Builder
			b.WriteString(indent + "<" + n.Data)
			for _, a := range attrs {
				fmt.Fprintf(&b, " %s=%q", a.Key, a.Val)
			}
			b.WriteString(">")
			lines = append(lines, b.String())
		}
		// Adjacent text nodes are one text to the reader.
		var text strings.Builder
		flush := func() {
			if joined := strings.Join(strings.Fields(text.String()), " "); joined != "" {
				lines = append(lines, indent+"  "+strconv.Quote(joined))
			}
			text.Reset()
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				text.WriteString(c.Data)
				continue
			}
			flush()
			walk(c, depth+1)
		}
		flush()
	}
	walk(n, 0)
	return lines
}
