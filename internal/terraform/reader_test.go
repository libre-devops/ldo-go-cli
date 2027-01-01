package terraform

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// readCases are the shared cases for reading, those with an error apart.
func readCases(t *testing.T) (readable, broken []yamltext.Ordered) {
	t.Helper()
	for _, found := range sharedcases.Cases(t, "tfpolicy-read") {
		if found.Has("error") {
			broken = append(broken, found)
		} else {
			readable = append(readable, found)
		}
	}
	return readable, broken
}

func reading(t *testing.T, text string) *Body {
	t.Helper()
	body, err := Read(text)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return body
}

// shape is a body as the cases write it.
func shape(body *Body) yamltext.Ordered {
	attributes := yamltext.Ordered{}
	for _, attribute := range body.Attributes {
		attributes = attributes.Set(attribute.Name, attribute.Text)
	}
	blocks := []any{}
	for _, block := range body.Blocks {
		written := yamltext.Ordered{{Key: "type", Value: block.Type}, {Key: "labels", Value: block.Labels}, {Key: "line", Value: block.Line}}
		blocks = append(blocks, append(written, shape(&block.Body)...))
	}
	return yamltext.Ordered{{Key: "attributes", Value: attributes}, {Key: "blocks", Value: blocks}}
}

func TestReading(t *testing.T) {
	readable, _ := readCases(t)
	for _, found := range readable {
		t.Run(sharedcases.Name(found), func(t *testing.T) {
			attributes, _ := found.Get("attributes")
			blocks, _ := found.Get("blocks")
			want := yamltext.Ordered{{Key: "attributes", Value: attributes}, {Key: "blocks", Value: blocks}}
			if got := shape(reading(t, sharedcases.Text(found, "text"))); sharedcases.Shape(got) != sharedcases.Shape(want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
}

func TestWhatCannotBeReadIsRefusedWithItsLine(t *testing.T) {
	_, broken := readCases(t)
	refused := map[string]string{
		"a \"b\n\" {}\n":            "line 1: a string is not closed",
		`a "b\`:                     "line 1: a string is not closed",
		"a \"b\\\n\" {}\n":          "line 1: a string is not closed",
		"a {\n  x = [\n    1,\n":    "line 2: a bracket is not closed",
		"a {\n  x = \"1":            "line 2: a string is not closed",
		"a = \"1\\":                 "line 1: a string is not closed",
		"a\n":                       "line 1: 'a' is followed by neither '=' nor '{'",
		"a":                         "line 1: 'a' has no value",
		"\u00a3 = 1\n":              "line 1: '\u00a3' starts neither an attribute nor a block",
		"a = /* EOT\n\nEOT\n":       "line 1: a heredoc or a comment is not closed",
		"a = /*EOT\n1\nEOT\n":       "line 1: a heredoc or a comment is not closed",
		"a = <<EOT\n1\nEOT more\n":  "line 1: a heredoc or a comment is not closed",
		"a = <<EOT 1\nEOT\n":        "line 1: a heredoc or a comment is not closed",
		"a = << EOT\n1\nEOT\n":      "line 1: a heredoc or a comment is not closed",
		"a = 1\n\nb = <<9T\n9T\n":   "line 3: a heredoc or a comment is not closed",
		"a = 1\n/* not closed \n":   "line 2: '/' starts neither an attribute nor a block",
		"a {\n\n  b {\n  }\n  c {}": "line 1: a block is not closed",
	}
	for _, found := range broken {
		refused[sharedcases.Text(found, "text")] = sharedcases.Text(found, "error")
	}
	for text, want := range refused {
		_, err := Read(text)
		var unreadable *UnreadableError
		if !errors.As(err, &unreadable) || err.Error() != want {
			t.Errorf("%q: %v, want %s", text, err, want)
			continue
		}
		if fmt.Sprintf("line %d: %s", unreadable.Line, unreadable.Reason) != want {
			t.Errorf("%q: %+v, want %s", text, unreadable, want)
		}
	}
}

// valuesIn is every value in a body, however deep, by the way to it, and the ways in the
// order of the text.
func valuesIn(body *Body, way string, found map[string]Value) map[string]Value {
	for _, attribute := range body.Attributes {
		found[way+attribute.Name] = attribute.Value
	}
	for number, block := range body.Blocks {
		valuesIn(&block.Body, fmt.Sprintf("%s%d/", way, number), found)
	}
	return found
}

func TestAValueCanBeChangedWhereItIsWithNothingElse(t *testing.T) {
	readable, _ := readCases(t)
	for _, found := range readable {
		t.Run(sharedcases.Name(found), func(t *testing.T) {
			text := sharedcases.Text(found, "text")
			before := valuesIn(reading(t, text), "", map[string]Value{})
			for changed, value := range before {
				if text[value.Start:value.End] != value.Text || value.Line != strings.Count(text[:value.Start], "\n")+1 {
					t.Errorf("%s is not where it is said to be: %+v", changed, value)
				}
				after := valuesIn(reading(t, text[:value.Start]+"true"+text[value.End:]), "", map[string]Value{})
				if len(after) != len(before) {
					t.Errorf("changing %s leaves %d values of %d", changed, len(after), len(before))
				}
				for way, held := range before {
					want := held.Text
					if way == changed {
						want = "true"
					}
					if after[way].Text != want {
						t.Errorf("changing %s makes %s %q", changed, way, after[way].Text)
					}
				}
			}
		})
	}
}

func TestOnlyALineFeedEndsAComment(t *testing.T) {
	read := []string{}
	for _, attribute := range reading(t, "a = 1 # one\rb = 2\nc = 3 // three\r\nd = 4 # four\r\n").Attributes {
		read = append(read, attribute.Name+" = "+attribute.Text)
	}
	if got := strings.Join(read, ", "); got != "a = 1, c = 3, d = 4" {
		t.Error(got)
	}
}

func TestAValueIsKnownWithoutTheCommentsInIt(t *testing.T) {
	text := "targets = [ # one\n  \"a#b\", /* \"c\", */ \"d\", // \"e\"\n] # more\nplain = 1\n"
	body := reading(t, text)
	targets, _ := body.Get("targets")
	if want := text[10:strings.Index(text, " # more")]; targets.Text != want {
		t.Errorf("%q, want %q", targets.Text, want)
	}
	if want := "[ \n  \"a#b\",  \"d\", \n]"; targets.Bare != want {
		t.Errorf("%q, want %q", targets.Bare, want)
	}
	if plain, _ := body.Get("plain"); plain.Bare != "1" || plain.Text != "1" {
		t.Errorf("%+v", plain)
	}
}

func TestAnObjectGivesTheStringOfAKey(t *testing.T) {
	for _, text := range []string{
		`x = { version = "1" }`,
		`x = { "version" = "1" }`,
		`x = { version : "1" }`,
		"x = {\n  \"version\": \"1\"\n}",
		`x = { min_version = "0", version = "1" }`,
		"x = {\n  # version = \"0\"\n  version = \"1\"\n}",
		"x = {\u00a0version\u00a0=\v\"1\"}",
		"x = { min-version = \"0\", \u00e9version = \"0\", version = \"1\" }",
	} {
		value, _ := reading(t, text).Get("x")
		if got := value.Field("version"); got != "1" {
			t.Errorf("%q: %q", text, got)
		}
		if value.Field("ersion") != "" || value.Field("source") != "" {
			t.Errorf("%q gives a key it does not have", text)
		}
	}
	if (Value{Bare: "1"}).Field("x") != "" {
		t.Error("a number gives a key")
	}
}

func TestBlocksAreFoundByTypeOrAllOfThemHoweverDeep(t *testing.T) {
	body := reading(t, "a {\n  b {\n    b {}\n  }\n}\nb {}\nc {}\n")
	places := func(blocks []*Block) string {
		found := []string{}
		for _, block := range blocks {
			found = append(found, fmt.Sprintf("%d%s", block.Line, block.Type))
		}
		slices.Sort(found)
		return strings.Join(found, " ")
	}
	if got := places(body.Of("a", "c")); got != "1a 7c" {
		t.Error(got)
	}
	if got := places(body.Of("b")); got != "6b" {
		t.Error(got)
	}
	if got := places(body.AllBlocks()); got != "1a 2b 3b 6b 7c" {
		t.Error(got)
	}
}

func TestABlockGoesByItsLastLabelOrItsType(t *testing.T) {
	names := []string{}
	for _, block := range reading(t, "policy {}\nresource_policy \"widget\" \"big\" {}\nlocals bare {}\n").Blocks {
		names = append(names, block.Name())
	}
	if got := strings.Join(names, " "); got != "policy big bare" {
		t.Error(got)
	}
}

func TestANameGivenTwiceKeepsItsPlaceAndItsLastValue(t *testing.T) {
	body := reading(t, "a = 1\nb = 2\na = 3\nA = 4\n")
	found := []string{}
	for _, attribute := range body.Attributes {
		found = append(found, attribute.Name+attribute.Text)
	}
	if got := strings.Join(found, " "); got != "a3 b2 A4" || !body.Has("A") || body.Has("c") {
		t.Error(got)
	}
}

func TestATextNestedVeryDeepIsRead(t *testing.T) {
	const deep = 5000
	body := reading(t, strings.Repeat("a {\n", deep)+"x = "+strings.Repeat("(", deep)+"1"+strings.Repeat(")", deep)+"\n"+strings.Repeat("}\n", deep))
	if got := len(body.AllBlocks()); got != deep {
		t.Error(got)
	}
	if body := reading(t, ""); len(body.Blocks)+len(body.Attributes) != 0 {
		t.Error(body)
	}
}
