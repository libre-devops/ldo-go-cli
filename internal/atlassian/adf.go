package atlassian

import (
	"errors"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Atlassian Document Format, as far as plain text goes: the document a comment is sent
// as, and the text of one that was read.
//
// Jira's REST API (v3) takes and gives rich text as a document of nodes, never a string.
// DocumentFromText writes text as plain paragraphs, one for each line; DocumentText reads
// any document back to its lines of text, leaving its formatting behind. TextLines is
// what the two agree a text is, so text that was sent compares equal to itself once read.

// lineNodes are the nodes that end a line of text: one that follows starts on the next.
var lineNodes = map[string]bool{"paragraph": true, "heading": true, "codeBlock": true}

// standsFor is the inline nodes that stand for text they carry in attrs, and where.
var standsFor = map[string]string{"mention": "text", "emoji": "text", "status": "text", "inlineCard": "url"}

// TextLines is the lines of text that have something in them, without the spaces around
// each.
func TextLines(text string) []string {
	var found []string
	for _, line := range strings.FieldsFunc(text, isLineBreak) {
		if trimmed := strings.TrimFunc(line, util.PythonSpace); trimmed != "" {
			found = append(found, trimmed)
		}
	}
	return found
}

// DocumentFromText is a document of plain paragraphs, one for each line of text with
// something in it. Text with nothing in it is no document at all: an error, and a
// library caller's own mistake.
func DocumentFromText(text string) (httpx.Object, error) {
	lines := TextLines(text)
	if len(lines) == 0 {
		return nil, errors.New("a document needs some text")
	}
	content := make([]any, len(lines))
	for index, line := range lines {
		content[index] = httpx.Object{"type": "paragraph", "content": []any{httpx.Object{"type": "text", "text": line}}}
	}
	return httpx.Object{"type": "doc", "version": 1, "content": content}, nil
}

// DocumentText is the text of document, a line for each of its paragraphs, headings and
// code blocks, as TextLines would give it. Nothing for something that is not a document.
func DocumentText(document any) string {
	return strings.Join(TextLines(nodeText(document)), "\n")
}

// nodeText is the text within one node, each line of it ended.
func nodeText(value any) string {
	node, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	kind, _ := node["type"].(string)
	switch {
	case kind == "text":
		text, _ := node["text"].(string)
		return text
	case kind == "hardBreak":
		return "\n"
	case standsFor[kind] != "":
		attrs, _ := node["attrs"].(map[string]any)
		said, _ := attrs[standsFor[kind]].(string)
		return said
	}
	var inner strings.Builder
	children, _ := node["content"].([]any)
	for _, child := range children {
		inner.WriteString(nodeText(child))
	}
	if lineNodes[kind] {
		inner.WriteString("\n")
	}
	return inner.String()
}

// isLineBreak reports whether a character ends a line to Python's str.splitlines, which
// the Python ldo splits a comment's text with: more than the line feed and the carriage
// return.
func isLineBreak(char rune) bool {
	switch char {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}
