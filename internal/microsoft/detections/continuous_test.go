package detections

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// noteRows is notes as the shared cases write them: [line, column, severity, rule, message].
func noteRows(notes []jsontext.Note) []any {
	rows := []any{}
	for _, note := range notes {
		rows = append(rows, []any{note.Line, note.Column, note.Severity, note.Rule, note.Message})
	}
	return rows
}

// Every query case in the shared detection-continuous.json, which the Python ldo and
// LibreDevOpsHelpers' Test-LdoDetectionRule meet too. Its rule cases, which read a file,
// are the file check's.
func TestSharedContinuousQueryCases(t *testing.T) {
	for _, shared := range sharedcases.Cases(t, "detection-continuous") {
		t.Run(sharedcases.Name(shared), func(t *testing.T) {
			wanted, _ := shared.Get("notes")
			found := noteRows(ContinuousProblems(sharedcases.Text(shared, "query")))
			if got, want := sharedcases.Shape(found), sharedcases.Shape(wanted); got != want {
				t.Errorf("notes:\n got %s\nwant %s", got, want)
			}
		})
	}
}

func sorted(names []string) []any {
	inOrder := append([]string(nil), names...)
	sort.Strings(inOrder)
	listed := make([]any, len(inOrder))
	for index, name := range inOrder {
		listed[index] = name
	}
	return listed
}

func TestTheListsAreTheSharedFiles(t *testing.T) {
	held, _ := sharedcases.File(t, "detection-continuous").Get("limits")
	limits, _ := held.(yamltext.Ordered)
	inOrder := make([]any, len(ContinuousOperators))
	for index, operator := range ContinuousOperators {
		inOrder[index] = operator
	}
	for key, found := range map[string][]any{
		"tables":        sorted(ContinuousTables),
		"operators":     inOrder,
		"functions":     sorted(ContinuousFunctions),
		"email_columns": sorted(ContinuousEmailColumns),
	} {
		wanted, _ := limits.Get(key)
		if got, want := sharedcases.Shape(found), sharedcases.Shape(wanted); got != want {
			t.Errorf("%s:\n got %s\nwant %s", key, got, want)
		}
	}
	held, _ = limits.Get("instead")
	instead, _ := held.(yamltext.Ordered)
	if len(instead) != len(ContinuousInstead) {
		t.Errorf("instead holds %d, the shared file %d", len(ContinuousInstead), len(instead))
	}
	for _, pair := range instead {
		if ContinuousInstead[pair.Key] != pair.Value {
			t.Errorf("instead of %s: %q, want %q", pair.Key, ContinuousInstead[pair.Key], pair.Value)
		}
	}
}

func TestIsContinuous(t *testing.T) {
	for _, tc := range []struct {
		frequency any
		want      bool
	}{
		{"PT0S", true}, {"pt0s", true}, {" PT0S ", true}, {"PT1H", false}, {0, false}, {nil, false},
		// White space as Python strips it, and no more.
		{"\u00a0PT0S\x1f", true}, {"\u200bPT0S", false},
	} {
		if got := IsContinuous(tc.frequency); got != tc.want {
			t.Errorf("IsContinuous(%#v) = %v, want %v", tc.frequency, got, tc.want)
		}
	}
}

func rules(notes []jsontext.Note) []string {
	found := []string{}
	for _, note := range notes {
		found = append(found, note.Rule)
	}
	return found
}

func TestAQueryThatIsOnlyLetsHasNoTableToCheck(t *testing.T) {
	found := rules(ContinuousProblems("let a = 1;\nlet b = 2;"))
	if want := []string{"continuous-let", "continuous-let"}; !reflect.DeepEqual(found, want) {
		t.Errorf("rules %v, want %v", found, want)
	}
}

func TestADashedNameIsOneOperatorOnlyWhenWrittenTogether(t *testing.T) {
	notes := ContinuousProblems("DeviceEvents | mv-expand A")
	if len(notes) != 1 || !strings.HasPrefix(notes[0].Message, "mv-expand is not") {
		t.Errorf("mv-expand: %+v", notes)
	}
	if notes := ContinuousProblems("DeviceEvents | project A - B"); len(notes) != 0 {
		t.Errorf("a subtraction: %+v", notes)
	}
}

func TestAPipeAtTheEndNamesNoOperator(t *testing.T) {
	if notes := ContinuousProblems("DeviceEvents |"); len(notes) != 0 {
		t.Errorf("%+v", notes)
	}
}

func TestATokenKnowsWhereItEnds(t *testing.T) {
	tokens, comments := ReadTokens(`A | where B == "c" // d`)
	if last := tokens[len(tokens)-1]; last.Text != `"c"` || last.End() != 18 {
		t.Errorf("the last token is %q, ending at %d", last.Text, last.End())
	}
	if len(comments) != 1 || comments[0].Text != "// d" {
		t.Errorf("comments: %+v", comments)
	}
}

// Python counts characters where Go counts bytes: a place after text that is not ASCII is
// counted in characters, and so is where a token starts and ends.
func TestPlacesAreCountedInCharacters(t *testing.T) {
	query := "DeviceEvents\n| where Name == \"caf\u00e9 \U0001F600\" // d\u00e9j\u00e0\n| take 1"
	tokens, comments := ReadTokens(query)
	if text := tokens[5]; text.Kind != TokenString || text.Start != 29 || text.End() != 37 {
		t.Errorf("the string is %+v, ending at %d", text, text.End())
	}
	if len(comments) != 1 || comments[0].Start != 38 || comments[0].End() != 45 {
		t.Errorf("comments: %+v", comments)
	}
	notes := ContinuousProblems(query)
	want := []jsontext.Note{
		{Line: 2, Column: 26, Severity: "error", Rule: "continuous-comment",
			Message: "a continuous rule may hold no comments: say it in the rule's description instead"},
		{Line: 3, Column: 3, Severity: "error", Rule: "continuous-operator",
			Message: "take is not one of the operators a continuous rule may use: where, extend, project, parse, " +
				"parse-kv, project-away, project-rename"},
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("notes:\n got %+v\nwant %+v", notes, want)
	}
}

func kinds(tokens []Token) string {
	var said []string
	for _, token := range tokens {
		said = append(said, token.Kind+":"+token.Text)
	}
	return strings.Join(said, " ")
}

// Each form of token, as the Python's pattern reads it, with the ways each can fall short.
func TestTokensAreReadAsThePythonReadsThem(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"a\u00a0b\x1fc\u3000d", "word:a word:b word:c word:d"},
		{"``` a\n// b ``` x", "string:``` a\n// b ``` word:x"},
		{"~~~a~~~~", "string:~~~a~~~ other:~"},
		{"```a", "other:` other:` other:` word:a"},
		{"``````", "string:``````"},
		{`@"a""b" h@'c''d' H"e\"f" h'g'`, `string:@"a""b" string:h@'c''d' string:H"e\"f" string:h'g'`},
		{`@"a""b`, `string:@"a" other:" word:b`},
		{`@'a''`, `string:@'a' other:'`},
		{"@'a\n'", "other:@ other:' word:a other:'"},
		{`@x h@ h`, `other:@ word:x word:h other:@ word:h`},
		{`"a\`, `other:" word:a other:\`},
		{"\"a\\\nb\"", "string:\"a\\\nb\""},
		{"'a\nb'", "other:' word:a word:b other:'"},
		{"0x1Fg 0xg 0x", "number:0x1F word:g number:0xg number:0x"},
		{"1.5e-3 1e 1e+ 1.x 1..2 30m 2.5h 1e5x", "number:1.5e-3 number:1e number:1e other:+ number:1 other:. word:x " +
			"number:1 other:.. number:2 number:30m number:2.5h number:1e5x"},
		{"!has !has_cs !hasprefix !in~ !in !between", "word:!has word:!has_cs word:!hasprefix word:!in~ word:!in word:!between"},
		{"!inside !in~x !has~ !", "other:! word:inside other:! word:in~ word:x other:! word:has other:~ other:!"},
		{"in~ int in~~ hint.strategy hint. hint.9", "word:in~ word:int word:in~ other:~ word:hint.strategy word:hint " +
			"other:. word:hint other:. number:9"},
		{"$left.a a$b _x9", "word:$left other:. word:a word:a word:$b word:_x9"},
		{"== =~ != !~ <= >= => .. = < > . !", "other:== other:=~ other:!= other:!~ other:<= other:>= other:=> other:.. " +
			"other:= other:< other:> other:. other:!"},
		{"caf\u00e9", "word:caf other:\u00e9"},
		{"a / b // c", "word:a other:/ word:b"},
	} {
		tokens, _ := ReadTokens(tc.query)
		if got := kinds(tokens); got != tc.want {
			t.Errorf("%q:\n got %s\nwant %s", tc.query, got, tc.want)
		}
	}
	if tokens, comments := ReadTokens(""); tokens != nil || comments != nil {
		t.Errorf("an empty query: %v %v", tokens, comments)
	}
}

func TestAProblemIsPlacedByItsLineAndPosition(t *testing.T) {
	text := []rune("ab\ncd\n")
	for offset, want := range map[int][2]int{0: {1, 1}, 2: {1, 3}, 3: {2, 1}, 6: {3, 1}, 99: {3, 1}, -1: {1, 1}} {
		if line, position := placeAt(text, offset); line != want[0] || position != want[1] {
			t.Errorf("placeAt(%d) = %d, %d, want %v", offset, line, position, want)
		}
	}
}
