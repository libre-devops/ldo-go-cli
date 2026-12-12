package yamlcheck

import (
	"fmt"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The Python's tests of core.yaml_check, but for the shared cases (shared_test.go): YAML
// 1.1's numbers against PyYAML itself, and Terraform's dates as Terraform 1.16.1's
// yamldecode gave them, since neither PyYAML nor Terraform can run here.

// YAML 1.1's numbers ------------------------------------------------------------------------

// The texts are the Python test's own, made of what numbers are written with, and what
// PyYAML made of each written plain is in testdata/python.json, as testdata/python.py
// asked it.
func TestYAML11NumbersAreReadAsPyYAMLReadsThem(t *testing.T) {
	numbers := 0
	texts := readPythonFile(t, "testdata/python.json").Numbers
	if len(texts) != 3000 {
		t.Fatalf("%d texts, where the Python's test has 3000", len(texts))
	}
	for _, item := range texts {
		if item.pyyaml != nil {
			numbers++
		}
		number, taken := YAML11Number(item.text)
		if !sameAsPython(number, taken, item.pyyaml) {
			t.Errorf("YAML11Number(%q) is %v (%v), where PyYAML has %s", item.text, number, taken, shownAnswer(item.pyyaml))
		}
	}
	if numbers <= 250 { // enough of them are numbers for the test to bite
		t.Errorf("only %d of the texts are numbers", numbers)
	}
}

// Terraform's dates -------------------------------------------------------------------------

// What Terraform 1.16.1's yamldecode gave for each, written plain; "" where it kept the
// text as it was.
var terraformDates = [][2]string{
	{"2026-09-24", "2026-09-24T00:00:00Z"},
	{"2026-9-4", "2026-09-04T00:00:00Z"},
	{"2026-09-24T10:00:00.5+01:00", "2026-09-24T10:00:00+01:00"},
	{"2026-09-24 10:00:00", "2026-09-24T10:00:00Z"},
	{"2026-09-24  1:2:3", "2026-09-24T01:02:03Z"},
	{"2026-09-24t10:00:00+00:60", "2026-09-24T10:00:00+01:00"},
	{"2026-09-24T10:00:00,5Z", "2026-09-24T10:00:00Z"},
	{"2026-09-24T10:00:00-00:00", "2026-09-24T10:00:00Z"},
	{"2026-09-24T10:00:00+24:00", "2026-09-24T10:00:00+24:00"},
	{"2024-02-29", "2024-02-29T00:00:00Z"},
	{"0000-02-29", "0000-02-29T00:00:00Z"},
	{"2026-02-30", ""},
	{"1900-02-29", ""},
	{"2026-04-31", ""},
	{"2026-13-01", ""},
	{"2026-09-24T24:00:00Z", ""},
	{"2026-09-24T10:60:00Z", ""},
	{"2026-09-24T10:00:00+25:00", ""},
	{"2026-09-24T10:00:00+00:61", ""},
	{"2026-09-24T10:00:00+01", ""},
	{"2026-09-24T10:00:00", ""},
	{"2026-09-24 10:00:00 +01:00", ""},
	{"2026-09-24T10:00:00.Z", ""},
	{"26-09-24", ""},
}

func TestDatesAreRewrittenAsTerraformRewritesThem(t *testing.T) {
	for _, item := range terraformDates {
		text, expected := item[0], item[1]
		t.Run(text, func(t *testing.T) {
			rewritten, taken := TerraformDate(text)
			if !taken || rewritten == text {
				rewritten = ""
			}
			if expected == text {
				expected = ""
			}
			if rewritten != expected {
				t.Errorf("TerraformDate(%q) gives %q, want %q", text, rewritten, expected)
			}
		})
	}
}

func TestAWordIsABooleanAsTerraformTakesIt(t *testing.T) {
	for _, item := range []struct {
		text         string
		truth, taken bool
	}{
		{"yes", true, true}, {"On", true, true}, {"Y", true, true}, {"OFF", false, true}, {"n", false, true},
		{"true", false, false}, {"yEs", false, false}, {"nope", false, false}, {"", false, false}, {"0", false, false},
	} {
		t.Run(item.text, func(t *testing.T) {
			truth, taken := TerraformBoolean(item.text)
			if truth != item.truth || taken != item.taken {
				t.Errorf("TerraformBoolean(%q) is %v, %v, want %v, %v", item.text, truth, taken, item.truth, item.taken)
			}
		})
	}
}

// What the cases do not reach ---------------------------------------------------------------

// placed is notes as their lines, columns (when asked) and rules.
func placed(notes []jsontext.Note, columns bool) string {
	found := ""
	for _, note := range notes {
		if columns {
			found += fmt.Sprintf("(%d, %d, %s)", note.Line, note.Column, note.Rule)
		} else {
			found += fmt.Sprintf("(%d, %s)", note.Line, note.Rule)
		}
	}
	return found
}

func TestANoteIsSortedIntoPlaceWithTheReadersOwn(t *testing.T) {
	notes := Check("a: 1\nb: on\na: 2\n", nil)
	if got, want := placed(notes, false), "(2, boolean-word)(3, duplicate-key)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestATaggedOrQuotedValueIsWhatItSaysEverywhere(t *testing.T) {
	notes := Check("a: !!str yes\nb: 'on'\nc: \"2026-09-24\"\nd: !!float 010\n", nil)
	if len(notes) != 0 {
		t.Errorf("got the notes\n%s\nwant none", writtenNotes(notes))
	}
}

func TestASchemaChecksEachDocumentAndItsNotesTakeTheirPlaces(t *testing.T) {
	schema, err := jsonschema.New(yamltext.Ordered{{Key: "required", Value: []any{"name"}}}, "rule.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	notes := Check("name: on\n---\nkind: x\n", schema)
	if got, want := placed(notes, true), "(1, 7, boolean-word)(3, 1, schema-required)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// What the Python's tests do not reach -----------------------------------------------------

func TestATextThatHoldsNoDocumentIsEmpty(t *testing.T) {
	for _, text := range []string{"", "\n", "# only a comment\n"} {
		notes := Check(text, nil)
		if len(notes) != 1 || notes[0].Rule != "empty" || notes[0].Severity != "error" || notes[0].Line != 1 || notes[0].Column != 1 {
			t.Errorf("Check(%q) gives\n%s\nwant one error, empty, at 1:1", text, writtenNotes(notes))
		}
	}
}

func TestATextThatCannotBeReadIsNotCheckedAgainstTheSchema(t *testing.T) {
	schema, err := jsonschema.FromText(`{"required": ["name"]}`, "rule.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	notes := Check("kind: [x\n", schema)
	if len(notes) != 1 || notes[0].Severity != "error" {
		t.Errorf("got the notes\n%s\nwant the reader's error alone", writtenNotes(notes))
	}
}

func TestAWholeNumberOfMoreDigitsThanPythonWritesIsNoNumber(t *testing.T) {
	nines := func(count int) string {
		text := make([]byte, count)
		for index := range text {
			text[index] = '9'
		}
		return string(text)
	}
	if _, taken := YAML11Number(nines(4300)); !taken {
		t.Error("4300 digits are a number")
	}
	for _, text := range []string{nines(4301), "-" + nines(4301), "1" + nines(4300) + ":30", "0b_", "0x_"} {
		if number, taken := YAML11Number(text); taken {
			t.Errorf("YAML11Number(%.20q...) is %.20v, want no number", text, number)
		}
	}
}
