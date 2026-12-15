package atlassian

import (
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

func paragraph(nodes ...any) map[string]any {
	return map[string]any{"type": "paragraph", "content": nodes}
}

func said(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func TestTextIsSentAsAParagraphForEachLineWithSomethingInIt(t *testing.T) {
	document, err := DocumentFromText("  Patched tonight. \n\n\tRebooted at 02:00\n")
	want := map[string]any{"type": "doc", "version": 1,
		"content": []any{paragraph(said("Patched tonight.")), paragraph(said("Rebooted at 02:00"))}}
	if err != nil || !reflect.DeepEqual(document, want) {
		t.Fatalf("document %v, error %v", document, err)
	}
}

func TestTextWithNothingInItIsNoDocument(t *testing.T) {
	for name, nothing := range map[string]string{"empty": "", "spaces": "  ", "blank lines": "\n \n\t"} {
		if lines := TextLines(nothing); len(lines) != 0 {
			t.Errorf("%s: lines %q", name, lines)
		}
		document, err := DocumentFromText(nothing)
		// A library caller's own mistake, so none of this tool's kinds of error.
		if err == nil || !strings.Contains(err.Error(), "needs some text") || errs.As(err) != nil || document != nil {
			t.Errorf("%s: document %v, error %v", name, document, err)
		}
	}
}

func TestTextThatWasSentReadsBackAsItself(t *testing.T) {
	text := "Patched tonight.\nRebooted at 02:00"
	document, err := DocumentFromText("\n  " + text + "  \n")
	if err != nil || DocumentText(document) != text {
		t.Fatalf("read %q, error %v", DocumentText(document), err)
	}
	if got := strings.Join(TextLines(text), "\n"); got != text {
		t.Fatalf("lines %q", got)
	}
}

func TestADocumentsFormattingIsLeftBehindAndItsLinesKept(t *testing.T) {
	strong := said("patch")
	strong["marks"] = []any{map[string]any{"type": "strong"}}
	document := map[string]any{
		"type":    "doc",
		"version": 1,
		"content": []any{
			map[string]any{"type": "heading", "attrs": map[string]any{"level": 2}, "content": []any{said("Plan")}},
			paragraph(
				said("Ask "),
				map[string]any{"type": "mention", "attrs": map[string]any{"id": "acc2", "text": "@Ben Brown"}},
				said(" first "),
				map[string]any{"type": "emoji", "attrs": map[string]any{"shortName": ":ok:", "text": "OK"}},
				map[string]any{"type": "hardBreak"},
				said("then see "),
				map[string]any{"type": "inlineCard", "attrs": map[string]any{"url": "https://example.com/runbook"}},
				map[string]any{"type": "status", "attrs": map[string]any{"text": "DONE", "color": "green"}},
			),
			map[string]any{"type": "bulletList", "content": []any{
				map[string]any{"type": "listItem", "content": []any{paragraph(said("drain"))}},
				map[string]any{"type": "listItem", "content": []any{paragraph(strong)}},
			}},
			map[string]any{"type": "codeBlock", "content": []any{said("systemctl restart app")}},
			map[string]any{"type": "rule"},
			paragraph(),
		},
	}
	want := []string{
		"Plan",
		"Ask @Ben Brown first OK",
		"then see https://example.com/runbookDONE",
		"drain",
		"patch",
		"systemctl restart app",
	}
	if got := strings.Split(DocumentText(document), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestSomethingThatIsNotADocumentHasNoText(t *testing.T) {
	broken := map[string]any{
		"none":             nil,
		"a string":         "Seen it",
		"a list":           []any{},
		"no content":       map[string]any{"type": "doc"},
		"text for content": map[string]any{"type": "doc", "content": "Seen it"},
		"odd nodes":        map[string]any{"type": "doc", "content": []any{nil, 7, map[string]any{"type": "text", "text": 7}}},
		"no attrs": map[string]any{"type": "doc", "content": []any{
			map[string]any{"type": "mention"}, map[string]any{"type": "emoji", "attrs": map[string]any{"text": 1}}}},
		"an odd type": map[string]any{"type": []any{"doc"}, "content": []any{map[string]any{"type": 7, "text": "Seen it"}}},
	}
	for name, document := range broken {
		if got := DocumentText(document); got != "" {
			t.Errorf("%s: read %q", name, got)
		}
	}
}

// The Python ldo splits a text with str.splitlines and trims each line with str.strip,
// which know more line breaks and more white space than Go's own do: a comment has to
// come out the same from both, or the one would not find the other's.
func TestLinesAreSplitAndTrimmedAsPythonDoes(t *testing.T) {
	text := "one\r\ntwo\vthree\ffour\x1cfive\x1dsix\x1eseven\u0085eight nine  ten \n\x1f eleven \x1f\n a\x1fb \n"
	want := []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "a\x1fb"}
	if got := TextLines(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}
