package jsonschema

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The Python's tests of core.json_schema, but for the shared cases (shared_test.go) and
// the documents held to jsonschema (broken_test.go); and then what they do not reach.

// A schema is what core/jsontext checks a document against.
var _ jsontext.Checker = (*Schema)(nil)

// read is a JSON text as the one document it holds.
func read(t *testing.T, text string) any {
	t.Helper()
	parsed, err := jsontext.Parse(text, false)
	if err != nil || len(parsed.Documents) != 1 {
		t.Fatalf("%s is not one JSON document: %v", text, err)
	}
	return parsed.Documents[0]
}

// schemaOf is the schema written in text as JSON.
func schemaOf(t *testing.T, text string) *Schema {
	t.Helper()
	schema, err := New(read(t, text), "test.schema.json")
	if err != nil {
		t.Fatalf("the schema %s is refused: %v", text, err)
	}
	return schema
}

// messages is what a schema, written as JSON, finds in a document.
func messages(t *testing.T, schema string, document any) []string {
	t.Helper()
	found := []string{}
	for _, problem := range schemaOf(t, schema).Check(document) {
		found = append(found, problem.Message)
	}
	return found
}

// expect fails unless a schema finds in a document, both written as JSON, the messages
// wanted and no more.
func expect(t *testing.T, schema, document string, wanted ...string) {
	t.Helper()
	expectOf(t, schema, read(t, document), wanted...)
}

func expectOf(t *testing.T, schema string, document any, wanted ...string) {
	t.Helper()
	if got := messages(t, schema, document); !slices.Equal(got, wanted) {
		t.Errorf("%s with %v gives\n  %s\nwant\n  %s", schema, document, strings.Join(got, "\n  "), strings.Join(wanted, "\n  "))
	}
}

// refusal is why a schema, written as JSON, is refused.
func refusal(t *testing.T, schema string) string {
	t.Helper()
	_, err := New(read(t, schema), "test.schema.json")
	if err == nil {
		t.Fatalf("the schema %s is not refused", schema)
	}
	if !errs.Is(err, errs.Input) {
		t.Errorf("the schema %s is refused with %v, which is no Input error", schema, err)
	}
	return err.Error()
}

// Reading a schema ------------------------------------------------------------------------

func TestASchemaIsReadFromJSONText(t *testing.T) {
	schema, err := FromText(`{"type": "object"}`, "rule.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	problems := schema.Check([]any{})
	if len(problems) != 1 || problems[0].Message != "the document: should be a map, but is a list" {
		t.Errorf("got %v", problems)
	}
	if schema.Name != "rule.schema.json" {
		t.Errorf("the schema is called %s", schema.Name)
	}
}

func TestASchemaThatIsNotOneJSONDocumentIsRefused(t *testing.T) {
	for name, item := range map[string][2]string{
		"empty":         {"", "cannot read the schema s.json: the input is empty"},
		"not-json":      {"{", "cannot read the schema s.json: not JSON"},
		"two-documents": {"{\"a\": 1}\n{\"b\": 2}\n", "cannot read the schema s.json: it holds more than one document"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := FromText(item[0], "s.json")
			if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), item[1]) {
				t.Errorf("got %v, want an Input error with %s", err, item[1])
			}
		})
	}
}

func TestAReferenceIsAJSONPointerWithItsEscapes(t *testing.T) {
	schema := `{
		"$defs": {"a/b": {"type": "string"}, "c~d": {"type": "integer"}, "e f": {"const": 1}},
		"allOf": [{"minimum": 3}],
		"properties": {
			"slash": {"$ref": "#/$defs/a~1b"},
			"tilde": {"$ref": "#/$defs/c~0d"},
			"space": {"$ref": "#/$defs/e%20f"},
			"item": {"$ref": "#/allOf/0"},
			"root": {"$ref": "#"}
		}
	}`
	expect(t, schema, `{"slash": 1, "tilde": "x", "space": 2, "item": 1, "root": 2}`,
		"slash: should be text, but is the number 1",
		"tilde: should be a whole number, but is the text x",
		"space: should be 1, but is the number 2",
		"item: 1 is less than 3",
		"root: 2 is less than 3",
	)
}

func TestAReferenceIntoAListMustNameAnItemInIt(t *testing.T) {
	for _, schema := range []string{
		`{"allOf": [true], "properties": {"a": {"$ref": "#/allOf/1"}}}`,
		`{"properties": {"a": {"$ref": "#/properties/a/type/x"}}}`,
	} {
		if got := refusal(t, schema); !strings.Contains(got, "names nothing in the schema") {
			t.Errorf("%s is refused with %s", schema, got)
		}
	}
}

func TestASchemasOwnIDMayEndInAHash(t *testing.T) {
	schema := `{
		"$id": "https://example.org/s.json#",
		"$defs": {"n": {"type": "integer"}},
		"properties": {"a": {"$ref": "https://example.org/s.json#/$defs/n"}}
	}`
	expect(t, schema, `{"a": "x"}`, "a: should be a whole number, but is the text x")
}

func TestUnknownKeywordsAndAnnotationsArePassedOver(t *testing.T) {
	expect(t, `{"title": "T", "format": "email", "x-custom": {"type": 5}, "default": 1}`, `"not an email"`)
}

// Checking --------------------------------------------------------------------------------

func TestAValueOfOneChoiceIsToldTheChoice(t *testing.T) {
	expect(t, `{"enum": ["on"]}`, `"off"`, `the document: should be "on", but is the text "off"`)
}

func TestTheNameMeantIsTheFirstOfTheNearestWithinAThirdOfTheLetters(t *testing.T) {
	for _, item := range []struct {
		word, properties, meant string
	}{
		{"Severity", `{"severity": true, "status": true}`, "severity"},
		{"sevrity", `{"severity": true}`, "severity"},
		{"sev", `{"severity": true}`, ""},
		{"Ab", `{"ac": true, "ab": true}`, "ab"},
		{"a", `{"b": true, "c": true}`, "b"},
		{"zz", `{"severity": true}`, ""},
	} {
		t.Run(item.word, func(t *testing.T) {
			schema := `{"properties": ` + item.properties + `, "additionalProperties": false}`
			found := messages(t, schema, yamltext.Ordered{{Key: item.word, Value: 1}})
			if len(found) == 0 {
				t.Fatal("no problem is found")
			}
			if item.meant != "" && !strings.Contains(found[0], "did you mean "+item.meant+"?") {
				t.Errorf("got %s, want it to ask: did you mean %s?", found[0], item.meant)
			}
			if item.meant == "" && strings.Contains(found[0], "did you mean") {
				t.Errorf("got %s, want no name offered", found[0])
			}
		})
	}
}

func TestANumberThatIsWholeIsAWholeNumberAndMultiplesCountWholeNumbers(t *testing.T) {
	expectOf(t, `{"type": "integer", "multipleOf": 5}`, 10.0)
	expectOf(t, `{"multipleOf": 2}`, 3.5, "the document: 3.5 is not a multiple of 2")
	expectOf(t, `{"type": "integer"}`, math.Inf(1), "the document: should be a whole number, but is the number .inf")
}

func TestTrueAnd1DifferAndMapsAreTheSameInAnyOrder(t *testing.T) {
	expect(t, `{"const": 1}`, `true`, "the document: should be 1, but is true")
	expect(t, `{"const": 1}`, `1.0`)
	expect(t, `{"const": {"a": 1, "b": [1, 2]}}`, `{"b": [1, 2.0], "a": 1}`)
	if found := messages(t, `{"const": [1, 2]}`, read(t, `[1]`)); len(found) == 0 {
		t.Error("[1] is taken for [1, 2]")
	}
	expect(t, `{"uniqueItems": true}`, `[1, true, "1", {"a": 1}, {"a": true}]`)
}

func TestAFormOfAnyTypeIsTheBestFitWithFewestProblems(t *testing.T) {
	expect(t, `{"anyOf": [{"minimum": 3}, {"type": "string"}, false]}`, `1`, "the document: 1 is less than 3")
	expect(t, `{"oneOf": [{"type": "integer", "minimum": 3}, {"type": "integer", "maximum": 0}]}`, `1`,
		"the document: 1 is less than 3")
}

func TestAValueNoFormTakesByItsTypeIsToldEveryType(t *testing.T) {
	expect(t, `{"anyOf": [false, {"type": ["string", "null"]}, {"type": "string"}]}`, `5`,
		"the document: should be text or null, but is the number 5")
}

func TestNeedsOneOfIsOnlySaidWhenTheFormsOnlyNameRequiredKeys(t *testing.T) {
	expect(t, `{"anyOf": [{"required": ["a", "b"]}, {"required": ["c"], "title": "C"}]}`, `{}`,
		"the document: needs one of a and b or c")
	expect(t, `{"anyOf": [{"required": ["a"]}, {"required": ["c"], "minProperties": 2}]}`, `{}`,
		"the document: has no a, which it needs")
	expect(t, `{"anyOf": [{"required": ["a"]}, true, {"required": []}]}`, `{}`)
}

func TestIfWithNoBranchForItsAnswerSaysNothing(t *testing.T) {
	schema := `{"if": {"type": "string"}, "then": {"minLength": 2}}`
	expect(t, schema, `5`)
	expect(t, schema, `"a"`, "the document: a has 1 character, fewer than the 2 it needs")
	expect(t, `{"if": {"type": "string"}, "else": {"minimum": 2}}`, `"a"`)
}

func TestDeprecatedWithNoDescriptionIsAWarningAlone(t *testing.T) {
	problems := schemaOf(t, `{"properties": {"old": {"deprecated": true}}}`).Check(read(t, `{"old": 1}`))
	if len(problems) != 1 {
		t.Fatalf("got %v, want one problem", problems)
	}
	if got := problems[0]; got.Severity != "warning" || !got.Key || got.Message != "old: is deprecated" {
		t.Errorf("got %s, key %v, %s", got.Severity, got.Key, got.Message)
	}
}

func TestADescriptionIsOneLineWithNoFinalFullStop(t *testing.T) {
	expect(t, `{"type": "string", "description": "  Two\n   lines.  "}`, `1`,
		"the document: should be text, but is the number 1 (Two lines)")
	expect(t, `{"type": "string", "description": " . "}`, `1`, "the document: should be text, but is the number 1")
}

func TestAPatternReadsAsECMA262ReadsIt(t *testing.T) {
	for _, item := range []struct {
		pattern, text string
		matches       bool
	}{
		{`^a\$$`, "a$", true},
		{"^[$]$", "$", true},
		{"^a$", "a\n", false},
		{"(?<=a)b", "ab", true},
		{"(?<!a)b", "ab", false},
		{`\bé`, "é", false}, // \b and \w are ASCII, as ECMA's are
		{"[^a]$", "b", true},
	} {
		t.Run(item.pattern, func(t *testing.T) {
			schema, err := New(yamltext.Ordered{{Key: "pattern", Value: item.pattern}}, "test.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			if found := len(schema.Check(item.text)) == 0; found != item.matches {
				t.Errorf("%q matches in %q: %v, want %v", item.pattern, item.text, found, item.matches)
			}
		})
	}
}

func TestAUnicodeCategoryIsTheCharactersInIt(t *testing.T) {
	for _, item := range []struct {
		pattern, text string
		matches       bool
	}{
		{`^[\p{L}][\p{L}0-9._]*$`, "é1.x", true},
		{`^[\p{L}][\p{L}0-9._]*$`, "1x", false},
		{`^[\p{L}][\p{L}0-9._]*$`, "ab-", false},
		{`^\p{Lu}+$`, "ÉA", true},
		{`^\p{Lu}+$`, "Éa", false},
		{`^\P{L}+$`, "12", true},
		{`^\P{L}+$`, "1a", false},
	} {
		schema, err := New(yamltext.Ordered{{Key: "pattern", Value: item.pattern}}, "test.schema.json")
		if err != nil {
			t.Fatal(err)
		}
		if found := len(schema.Check(item.text)) == 0; found != item.matches {
			t.Errorf("%q matches in %q: %v, want %v", item.pattern, item.text, found, item.matches)
		}
	}
}

// propertyNames and dependencies -----------------------------------------------------------

const named = `{
	"type": "object",
	"properties": {"name": {"type": "string"}, "version": {"const": "v1.9"}},
	"propertyNames": {"enum": ["name", "version", "$schema"]}
}`

func TestPropertyNamesThatListTheKeysTellAMisspeltOne(t *testing.T) {
	found := schemaOf(t, named).Check(read(t, `{"name": "x", "versoin": "v1.9"}`))
	if len(found) != 1 || found[0].Rule != "schema-unknown-key" ||
		found[0].Message != "versoin: not a key here: did you mean version?" {
		t.Errorf("got %v", found)
	}
	expect(t, named, `{"name": "x", "version": "v1.9", "$schema": "s"}`)
}

func TestPropertyNamesThroughAReferenceListTheKeysToo(t *testing.T) {
	schema := `{"definitions": {"keys": {"enum": ["a", "b"]}}, "propertyNames": {"$ref": "#/definitions/keys"}}`
	expect(t, schema, `{"a": 1, "c": 2}`, "c: not a key here: did you mean a?")
}

func TestPropertyNamesOfAnyOtherKindCheckEachNameAtItsKey(t *testing.T) {
	found := schemaOf(t, `{"propertyNames": {"pattern": "^[a-z]+$", "maxLength": 3}}`).
		Check(read(t, `{"ok": 1, "Bad": 2, "long": 3}`))
	if len(found) != 2 {
		t.Fatalf("got %v, want two problems", found)
	}
	for index, key := range []string{"Bad", "long"} {
		if path := found[index].Path; len(path) != 1 || path[0] != key || !found[index].Key {
			t.Errorf("problem %d is at %v, key %v", index, path, found[index].Key)
		}
	}
}

func TestAKeyAdditionalPropertiesRefusesIsToldOnce(t *testing.T) {
	schema := `{"properties": {"a": {}}, "additionalProperties": false, "propertyNames": {"enum": ["a"]}}`
	expect(t, schema, `{"b": 1}`, "b: not a key here: did you mean a?")
}

func TestDependenciesAreKeyNamesOrASchema(t *testing.T) {
	schema := `{"dependencies": {"a": ["b"], "c": {"properties": {"c": {"type": "number"}}}}}`
	expect(t, schema, `{"a": 1, "b": 2}`)
	expect(t, schema, `{"b": 2}`)
	expect(t, schema, `{"a": 1}`, "a: needs b beside it")
	expect(t, schema, `{"c": "x"}`, "c: should be a number, but is the text x")
	expect(t, schema, `{"c": 1}`)
}

func TestDependenciesThatCannotBeReadAreRefused(t *testing.T) {
	for schema, want := range map[string]string{
		`{"dependencies": ["a"]}`:             "dependencies that is not a map (#/dependencies)",
		`{"dependencies": {"a/b": ["b", 1]}}`: "a dependency that is not a list of key names (#/dependencies/a~1b)",
		`{"dependencies": {"a": 5}}`:          "not a schema (a map, or true or false) (#/dependencies/a)",
	} {
		if got := refusal(t, schema); got != "cannot use the schema test.schema.json: "+want {
			t.Errorf("%s is refused with %s", schema, got)
		}
	}
}

// What the Python's tests do not reach -----------------------------------------------------

// patternRefusal is why the schema {"pattern": pattern} is refused, or "".
func patternRefusal(pattern string) string {
	_, err := New(yamltext.Ordered{{Key: "pattern", Value: pattern}}, "rule.schema.json")
	if err == nil {
		return ""
	}
	return err.Error()
}

// What Python's re reads and Go's regexp cannot do is refused, with the Python's words
// for a pattern it cannot read. This is all of it.
func TestAPatternGosRegexpCannotDoIsRefused(t *testing.T) {
	deep := strings.Repeat("(", 301) + "a" + strings.Repeat(")", 301)
	for name, pattern := range map[string]string{
		"a group again by number": `(a)\1`,
		"a group again by name":   `(?P<n>a)(?P=n)`,
		"a choice by a group":     `(a)?(?(1)b|c)`,
		"a possessive star":       `a*+`,
		"a possessive plus":       `a++`,
		"a possessive question":   `a?+`,
		"a possessive count":      `a{2}+`,
		"an atomic group":         `(?>a)`,
		"a character by name":     `\N{BULLET}`,
		"unicode for a group":     `(?u:\w)`,
		"python's own dollar":     `(?#[)$`,
		"a repeat over a million": `a{1000001}`,
		"repeats over a million":  `(?:a{2000}){2000}`,
		"repeats that double":     strings.Repeat("(?:", 20) + "a" + strings.Repeat("){1,2}", 20),
		"groups 301 deep":         deep,
	} {
		t.Run(name, func(t *testing.T) {
			want := "cannot use the schema rule.schema.json: the pattern " + pattern +
				", which cannot be read as a regular expression here (#/pattern)"
			if got := patternRefusal(pattern); got != want {
				t.Errorf("got %.200s\nwant %.200s", got, want)
			}
		})
	}
}

// The same patterns just inside what is refused are read.
func TestAPatternJustInsideTheLimitsIsRead(t *testing.T) {
	for name, pattern := range map[string]string{
		"a repeat of a million":      `a{1000000}`,
		"repeats of a million":       `(?:a{1000}){1000}`,
		"a count over go's thousand": `^a{1001}$`,
		"groups 300 deep":            strings.Repeat("(", 300) + "a" + strings.Repeat(")", 300),
		"a lazy repeat":              `a*?b+?c??d{2}?`,
		"python's dollar in lines":   `(?m)(?#[)$`,
		"a named group":              `(?<year>[0-9]{4})-(?P<month>[0-9]{2})`,
		"looking ahead":              `a(?=b)`,
		"looking ahead for nothing":  `a(?!b*)`,
		"looking behind":             `(?<=a{2}|bc)d`,
		"looking behind for none":    `(?<!\n)$`,
		"a look inside a look":       `(?=(?<=a)b(?!c))`,
		"an empty look ahead":        `(?=)`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := patternRefusal(pattern); got != "" {
				t.Errorf("refused: %.200s", got)
			}
		})
	}
}

// Where the Python does not refuse a pattern but fails on it, it is refused here.
func TestAPatternPythonFailsOnIsRefused(t *testing.T) {
	for name, pattern := range map[string]string{
		"a count python cannot hold":     `a{4294967295}`,
		"a count of too many digits":     "a{" + strings.Repeat("9", 4301) + "}",
		"unicode for the whole pattern":  `(?u)a`,
		"groups deeper than python goes": strings.Repeat("(", 600) + "a" + strings.Repeat(")", 600),
	} {
		t.Run(name, func(t *testing.T) {
			if got := patternRefusal(pattern); !strings.HasSuffix(got, ", which cannot be read as a regular expression here (#/pattern)") {
				t.Errorf("got %.200s", got)
			}
		})
	}
}

// A pattern means what Python's re means by it under re.ASCII, where Go's regexp, handed
// the same text, would mean something else or refuse it.
func TestAPatternMeansWhatPythonMeansByIt(t *testing.T) {
	for _, item := range []struct {
		pattern, text string
		matches       bool
	}{
		{`^\s$`, "\v", true},          // Go's \s has no vertical tab
		{`^\s$`, "\u00a0", false},     // nor has ASCII's a no-break space
		{`^\S$`, "\u00a0", true},      //
		{`^\d$`, "\u0663", false},     // an Arabic-Indic digit
		{`^\w$`, "é", false},          //
		{`^\W$`, "é", true},           //
		{`^a{,3}$`, "aaa", true},      // Go reads {,3} as itself
		{`^a{,3}$`, "a{,3}", false},   //
		{`^a{$`, "a{", true},          // and a { that starts no count is itself to Python
		{`^x{1}{$`, "x{", true},       //
		{`^[[:alpha:]]$`, "a]", true}, // no POSIX classes: [ : a l p h, then ]
		{`^[[:alpha:]]$`, "b", false}, //
		{`^[[:alpha:]$`, ":", true},   // which Go's regexp refuses, for the class it never ends
		{`^[a\d-]+$`, "a-1", true},    //
		{`a\Z`, "a\n", false},         // \Z is the end alone, as $ is made to be
		{`^.$`, "\n", false},          //
		{`(?s)^.$`, "\n", true},       //
		{`(?m)^b`, "a\nb\nc", true},   //
		{`^b`, "a\nb\nc", false},      //
		{`(?m)^b$`, "a\nb\nc", false}, // $ is the end of the text whatever the flags, as the Python makes it
		{`(?m)^b$`, "a\nb", true},     //
		{`(?i)^k$`, "K", true},        //
		{`(?i)^k$`, "\u212a", false},  // the Kelvin sign: Go folds it to k, ASCII's (?i) does not
		{`(?i)^s$`, "\u017f", false},  // the long s
		{`(?i)^[^a]$`, "A", false},    //
		{`(?i)^é$`, "É", false},       // case is ASCII's alone
		{`(?x) ^ a b $ # the end`, "ab", true},
		{`^\x41\101\u0041\U00000041$`, "AAAA", true},
		{`^[\b]$`, "\b", true},                               // a backspace, in a class
		{`\B`, "", false},                                    // Python 3.13's \B finds nothing in no text
		{`^$|\B`, "", true},                                  //
		{`a\B`, "ab", true},                                  //
		{`\bé`, "aé", true},                                  // a is a word character and é is not, so a word ends between them
		{`\bé`, "é", false},                                  //
		{`a\b`, "aé", true},                                  // é is no word character, so a ends a word
		{`^(?:ab){1500}$`, strings.Repeat("ab", 1500), true}, // a count over Go's thousand
		{`^(?:ab){1500}$`, strings.Repeat("ab", 1499), false},
		{`^x{1001,1002}$`, strings.Repeat("x", 1003), false},
		{`^\U0001F600{2}$`, "\U0001F600\U0001F600", true},
		{`^(?!\[\[)(.*?)(?<!\]\])$`, "a [[token]] in it", true}, // as Microsoft's schemas have it
		{`^(?!\[\[)(.*?)(?<!\]\])$`, "[[token]]", false},        //
		{`^(?!\[\[)(.*?)(?<!\]\])$`, "", true},                  //
		{`(?<!a)b`, "b", true},                                  // nothing before it is not an a
		{`(?<=^a)b`, "aab", false},                              // ^ is the start of the text, not of the look
		{`a(?=$)`, "ab", false},                                 //
		{`(?=\B)`, "", false},                                   //
		{`^(?:(?=[a-z])\w){3}$`, "abc", true},                   //
		{`^(?:(?=[a-z])\w){3}$`, "ab1", false},                  //
		{`(?i)(?<=A)B`, "xab", true},                            //
		{`(?i)^\p{Lu}$`, "a", true},                             //
	} {
		schema, err := New(yamltext.Ordered{{Key: "pattern", Value: item.pattern}}, "test.schema.json")
		if err != nil {
			t.Errorf("%q is refused: %v", item.pattern, err)
			continue
		}
		if found := schema.Search(item.pattern, item.text); found != item.matches {
			t.Errorf("%q matches in %.40q: %v, want %v", item.pattern, item.text, found, item.matches)
		}
	}
}

// What Python refuses is refused, though Go's regexp would read it.
func TestAPatternPythonRefusesIsRefused(t *testing.T) {
	for _, pattern := range []string{
		`\z`, `[\P{L}]`, `\p{Q}`, `\p{Lq}`, `\p{LC}`, `\p{l}`, `\p{L`, `[a-\p{L}]`, `\pL`, `(?<=a*)b`, `(?<`, `(?<=`, `(?=a`, `^*`, `\b+`, `a**`, `a{2}{3}`, `(?i)a(?i)`, `a(?i)`, `\Q`, `\C`, `a{3,2}`, `[z-a]`,
		`[\d-z]`, `\8`, `\400`, `(?P<1>a)`, `(?<n>a)(?<n>b)`, `(?z)`, `(?-i)`, `(?L)a`, `(?i-i:a)`, `(`, `)`, `[`, `\`, `*`,
	} {
		if got := patternRefusal(pattern); got == "" {
			t.Errorf("%q is read", pattern)
		}
	}
}

func TestAPatternIsSearchedForAndAReferenceResolvedOnceRead(t *testing.T) {
	schema := schemaOf(t, `{
		"$defs": {"n": {"type": "integer"}},
		"properties": {"a": {"$ref": "#/$defs/n"}, "b": {"pattern": "^b+$"}}
	}`)
	if !schema.Search("^b+$", "bb") || schema.Search("^b+$", "ab") {
		t.Error("^b+$ is not searched for as it reads")
	}
	if schema.Search("^c$", "c") {
		t.Error("a pattern the schema has not got matches")
	}
	target, isMap := schema.Resolve("#/$defs/n").(yamltext.Ordered)
	if kind, _ := target.Get("type"); !isMap || kind != "integer" {
		t.Errorf("#/$defs/n resolves to %v", target)
	}
	if target := schema.Resolve("#"); target == nil {
		t.Error("# resolves to nothing")
	}
	for _, ref := range []string{"#/$defs/m", "other.json", "#anchor"} {
		if target := schema.Resolve(ref); target != nil {
			t.Errorf("%s resolves to %v", ref, target)
		}
	}
}

func TestNoSchemaFindsNothing(t *testing.T) {
	var schema *Schema
	if problems := schema.Check("anything"); problems != nil {
		t.Errorf("got %v", problems)
	}
}

func TestADocumentOfGosOwnValuesIsChecked(t *testing.T) {
	schema := `{"type": "object", "required": ["name"], "properties": {"count": {"type": "integer", "minimum": 2}, "tags": {"items": {"type": "string"}}}}`
	expectOf(t, schema, map[string]any{"count": 1, "tags": []string{"a"}},
		"the document: has no name, which it needs",
		"count: 1 is less than 2",
	)
	expectOf(t, schema, map[string]any{"name": "x", "count": int64(3), "tags": []any{1}},
		"tags[0]: should be text, but is the number 1")
}

func TestASchemaOfGosOwnValuesIsRead(t *testing.T) {
	schema, err := New(map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"enum": []string{"a", "b"}}}, "s.json")
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, problem := range schema.Check([]any{"c"}) {
		found = append(found, problem.Message)
	}
	if want := []string{"[0]: c is not one of a or b: did you mean a?"}; !slices.Equal(found, want) {
		t.Errorf("got %v, want %v", found, want)
	}
}

// A number that is not one (YAML's .nan) is neither more nor less than any, equal to
// none and a multiple of nothing, as Python has it; and an infinity is beyond every
// whole number, however big.
func TestNumbersThatAreNotFiniteAreComparedAsPythonComparesThem(t *testing.T) {
	nan := math.NaN()
	expectOf(t, `{"minimum": 1, "maximum": 1, "exclusiveMinimum": 1, "exclusiveMaximum": 1}`, nan)
	expectOf(t, `{"multipleOf": 2}`, nan, "the document: .nan is not a multiple of 2")
	expectOf(t, `{"const": 1}`, nan, "the document: should be 1, but is the number .nan")
	expectOf(t, `{"enum": [1, 2.5]}`, nan, "the document: .nan is not one of 1 or 2.5")
	expectOf(t, `{"type": "integer"}`, nan, "the document: should be a whole number, but is the number .nan")
	expectOf(t, `{"type": "number"}`, nan)
	expectOf(t, `{"uniqueItems": true}`, []any{nan, nan})
	expectOf(t, `{"uniqueItems": true}`, []any{math.Inf(1), math.Inf(1)},
		"[1]: the same as item 0 before it, where each item must differ")
	expectOf(t, `{"minimum": 9007199254740993}`, math.Inf(-1), "the document: -.inf is less than 9007199254740993")
	expectOf(t, `{"minimum": 9007199254740993}`, math.Inf(1))
	expectOf(t, `{"maximum": 123456789012345678901234567890}`, math.Inf(1),
		"the document: .inf is more than 123456789012345678901234567890")
	expectOf(t, `{"maximum": 123456789012345678901234567890}`, math.Inf(-1))
	expectOf(t, `{"multipleOf": 2}`, math.Inf(1), "the document: .inf is not a multiple of 2")
}

// A whole number and a float are compared exactly, as Python compares them, and not as
// two floats.
func TestAWholeNumberAndAFloatAreComparedExactly(t *testing.T) {
	expect(t, `{"const": 9007199254740993}`, `9007199254740992.0`,
		"the document: should be 9007199254740993, but is the number 9007199254740992.0")
	expect(t, `{"const": 9007199254740992}`, `9007199254740992.0`)
	expect(t, `{"exclusiveMinimum": 9007199254740992.0}`, `9007199254740993`)
	expect(t, `{"maximum": 9007199254740992.0}`, `9007199254740993`,
		"the document: 9007199254740993 is more than 9007199254740992.0")
	expect(t, `{"uniqueItems": true}`, `[9007199254740993, 9007199254740992.0]`)
	expect(t, `{"enum": [10]}`, `10.0`)
	expect(t, `{"minimum": 0.5}`, `0`, "the document: 0 is less than 0.5")
}

func TestARefusedKeywordComesWithAHint(t *testing.T) {
	_, err := New(read(t, `{"properties": {"a": {"contains": {}}}}`), "rule.schema.json")
	if err == nil {
		t.Fatal("the schema is read")
	}
	if got, want := err.Error(), "cannot use the schema rule.schema.json: contains, which this does not check (#/properties/a/contains)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	want := "this checks draft 7's keywords, and those later drafts share with it; check the files " +
		"with a tool that reads the whole of the schema's draft"
	if got := errs.HintOf(err); got != want {
		t.Errorf("the hint is %s, want %s", got, want)
	}
}

// A count past what Go's regexp takes in one (a thousand, less inside other counts) is
// written as several, which must take the very same numbers of the unit: every one from
// the least to the most, and no other.
func TestACountIsWrittenAsCountsGosRegexpTakesThatMatchTheSame(t *testing.T) {
	for _, copies := range []int{1, 2, 7, 300, 501, 1000} {
		room := mostCopies / copies
		for _, bounds := range [][2]int{
			{0, 2}, {0, room}, {0, room + 1}, {0, 2*room - 1}, {0, 2 * room}, {0, 2*room + 1}, {0, 3*room + room/2},
			{0, 5*room + 1}, {1, room + 1}, {2, 2}, {room, room}, {room + 1, room + 1}, {room, 2 * room}, {room + 1, room + 2},
			{2*room - 1, 4*room + 1}, {3 * room, 3 * room}, {2*room + 1, 2*room + 1}, {2, -1}, {room, -1}, {room + 5, -1},
			{3*room + 1, -1},
		} {
			least, most := bounds[0], bounds[1]
			written, inside := counted("x", copies, least, most)
			if inside > mostCopies {
				t.Errorf("x{%d,%d} with %d copies inside is written with %d, more than Go's regexp takes", least, most, copies, inside)
			}
			expression, err := regexp.Compile(`\A(?:` + written + `)\z`)
			if err != nil {
				t.Errorf("x{%d,%d} with %d copies inside is written as what Go's regexp refuses: %v", least, most, copies, err)
				continue
			}
			lengths := []int{0, 1, 2, least - 1, least, least + 1, most - 1, most, most + 1, 2*max(least, most) + 3}
			for run := 1; run <= 6; run++ {
				lengths = append(lengths, run*room-1, run*room, run*room+1, run*room+room/2)
			}
			for _, length := range lengths {
				if length < 0 {
					continue
				}
				wanted := length >= least && (most < 0 || length <= most)
				if found := expression.MatchString(strings.Repeat("x", length)); found != wanted {
					t.Errorf("x{%d,%d} with %d copies inside takes %d of them: %v, want %v", least, most, copies, length, found, wanted)
				}
			}
		}
	}
}

// A look is asked once at each place in a text, however many ways the pattern comes to it,
// so a long text takes no longer than its length squared.
func TestALookInsideARepeatIsQuick(t *testing.T) {
	schema := schemaOf(t, `{"pattern": "^(?:(?:(?!x)[a-z])*)*$"}`)
	if !schema.Search("^(?:(?:(?!x)[a-z])*)*$", strings.Repeat("a", 20000)) {
		t.Error("twenty thousand letters do not match")
	}
	if schema.Search("^(?:(?:(?!x)[a-z])*)*$", strings.Repeat("a", 20000)+"x") {
		t.Error("an x matches")
	}
}

// Checking changes nothing in a schema, so one may check many documents at once (which
// go test -race holds it to).
func TestOneSchemaChecksManyDocumentsAtOnce(t *testing.T) {
	schema := schemaOf(t, `{
		"$defs": {"n": {"type": "integer", "minimum": 2}},
		"properties": {"a": {"$ref": "#/$defs/n"}, "b": {"pattern": "^b+$"}, "c": {"anyOf": [{"$ref": "#"}, {"type": "null"}]}}
	}`)
	document := read(t, `{"a": 1, "b": "ab", "c": {"a": "x"}}`)
	want := []string{"a: 1 is less than 2", "b: ab does not match ^b+$", "c.a: should be a whole number, but is the text x"}
	var wait sync.WaitGroup
	for range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			found := []string{}
			for _, problem := range schema.Check(document) {
				found = append(found, problem.Message)
			}
			if !slices.Equal(found, want) {
				t.Errorf("got\n  %s\nwant\n  %s", strings.Join(found, "\n  "), strings.Join(want, "\n  "))
			}
			schema.Search("^b+$", "bb")
			schema.Resolve("#/$defs/n")
		}()
	}
	wait.Wait()
}
