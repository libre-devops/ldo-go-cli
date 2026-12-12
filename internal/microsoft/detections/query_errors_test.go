package detections

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

var officeRule = filepath.Join("rules", "endpoint", "office.yaml")

// ruleSource is where the query is in one of the rule files of testdata/query-sources.json,
// and the query, as the YAML reader finds them in the file's text: which must be as the
// Python ldo's reader found them, the query and the place of its value the file records.
func ruleSource(t *testing.T, name string) (source QuerySource, query, text string) {
	t.Helper()
	var file struct {
		Sources []struct {
			Name   string
			Text   string
			Query  string
			Line   int
			Column int
		}
	}
	golden(t, "query-sources.json", &file)
	for _, found := range file.Sources {
		if found.Name != name {
			continue
		}
		scanned := yamlreader.Scan(found.Text)
		if scanned.Err != nil || scanned.Places == nil {
			t.Fatalf("%s is not read: %v", name, scanned.Err)
		}
		query, _ = valueOf(mapping(scanned.Documents[0]), "query").(string)
		line, column := scanned.Places.At(0, value.Path{"query"}, false)
		if query != found.Query || line != found.Line || column != found.Column {
			t.Fatalf("%s: the query %q at %d:%d, where the Python reads %q at %d:%d", name, query, line, column, found.Query, found.Line, found.Column)
		}
		return SourceOf(officeRule, found.Text, line, column, query), query, found.Text
	}
	t.Fatalf("no rule file named %s", name)
	return QuerySource{}, "", ""
}

// engineSaid is the error the emulator client gives, as core/httpx writes it.
func engineSaid(message string) *errs.Error {
	failure := errs.APIf("kusto: POST /v1/rest/query HTTP 400 %s", message)
	failure.Status = 400
	return failure
}

// Where the query is -----------------------------------------------------------------------

func TestALiteralBlockIsPlacedWithItsHeaderLineAndIndent(t *testing.T) {
	source, _, _ := ruleSource(t, "literal")
	want := QuerySource{Path: officeRule, Line: 2, Column: 8, Block: &QueryBlock{Header: 2, Indent: 2}}
	if !reflect.DeepEqual(source, want) {
		t.Errorf("source %+v (block %+v)", source, source.Block)
	}
}

func TestABlockIndentedMoreOrWithABlankFirstLineStillMaps(t *testing.T) {
	for _, name := range []string{"indicator", "leading-blank"} {
		t.Run(name, func(t *testing.T) {
			source, query, text := ruleSource(t, name)
			if source.Block == nil {
				t.Fatal("no block")
			}
			lines := strings.Split(text, "\n")
			held := lines[source.Block.Header+2-1][source.Block.Indent:]
			if written := strings.Split(query, "\n")[1]; held != written {
				t.Errorf("the file holds %q where the query has %q", held, written)
			}
		})
	}
}

func TestAQueryThatIsNotALiteralBlockHasNoBlock(t *testing.T) {
	for _, name := range []string{"folded", "quoted", "plain"} {
		t.Run(name, func(t *testing.T) {
			if source, _, _ := ruleSource(t, name); source.Block != nil {
				t.Errorf("block %+v", source.Block)
			}
		})
	}
}

// As for a query reached through an alias, whose place is another node's.
func TestABlockTheFileDoesNotHoldAsReadHasNoBlock(t *testing.T) {
	for name, tc := range map[string]struct{ text, query string }{
		"no-text":      {"query: |\n", "\n"},
		"file-ends":    {"query: |", "DeviceEvents\n"},
		"file-differs": {"query: |\n  DeviceFileEvents\n", "DeviceEvents\n"},
		// And a line the file holds with nothing, or something else, before it.
		"no-indent": {"query: |\nDeviceEvents\n", "DeviceEvents\n"},
		"not-space": {"query: |\n- DeviceEvents\n", "DeviceEvents\n"},
	} {
		t.Run(name, func(t *testing.T) {
			want := QuerySource{Path: officeRule, Line: 1, Column: 8}
			if source := SourceOf(officeRule, tc.text, 1, 8, tc.query); !reflect.DeepEqual(source, want) {
				t.Errorf("source %+v (block %+v)", source, source.Block)
			}
		})
	}
	for _, place := range [][2]int{{0, 8}, {3, 8}, {1, 0}, {1, 9}, {1, 7}} {
		if source := SourceOf(officeRule, "query: |\n  DeviceEvents\n", place[0], place[1], "DeviceEvents\n"); source.Block != nil {
			t.Errorf("a block at %v, where there is no |", place)
		}
	}
}

// The file's lines end as it wrote them, and its indent is counted in characters.
func TestABlockIsFoundWhateverTheFilesLineEndsAndLetters(t *testing.T) {
	for name, text := range map[string]string{
		"windows":  "query: |\r\n  DeviceEvents\r\n  | take 1\r\n",
		"old-mac":  "query: |\r  DeviceEvents\r  | take 1\r",
		"no-break": "query: |\n\u00a0\u3000DeviceEvents\n",
	} {
		t.Run(name, func(t *testing.T) {
			source := SourceOf(officeRule, text, 1, 8, "DeviceEvents\n| take 1\n")
			if want := (&QueryBlock{Header: 1, Indent: 2}); !reflect.DeepEqual(source.Block, want) {
				t.Errorf("block %+v", source.Block)
			}
		})
	}
	source := SourceOf(officeRule, "caf\u00e9: |\n  \u00e9t\u00e9\n", 1, 7, "\u00e9t\u00e9\n")
	if want := (&QueryBlock{Header: 1, Indent: 2}); !reflect.DeepEqual(source.Block, want) {
		t.Errorf("block %+v", source.Block)
	}
}

func TestAPlaceMapsIntoTheFileOnlyForALineTheQueryHas(t *testing.T) {
	source, query, _ := ruleSource(t, "literal")
	if line, column, ok := source.Place(query, 2, 3); !ok || line != 4 || column != 5 {
		t.Errorf("place %d:%d, %v", line, column, ok)
	}
	for _, line := range []int{99, 0, -1, 5} {
		if _, _, ok := source.Place(query, line, 1); ok {
			t.Errorf("a place for line %d, which the query does not have", line)
		}
	}
	if _, _, ok := (QuerySource{Path: officeRule, Line: 1, Column: 8}).Place(query, 2, 3); ok {
		t.Error("a place in a query that is no block")
	}
}

// What is said -----------------------------------------------------------------------------

func TestASyntaxErrorIsSaidAtItsLineAndColumnInTheFile(t *testing.T) {
	source, query, _ := ruleSource(t, "literal")
	said := ExplainQuery(source, query, engineSaid("SYN0002: Query operator expected. (line 2, position 3)"), DefenderTables())
	if want := officeRule + ":4:5: the query failed: SYN0002: Query operator expected."; said != want {
		t.Errorf("said %q, want %q", said, want)
	}
}

func TestASyntaxErrorInAFoldedQueryIsAtItsStartWithThePlaceInTheQuery(t *testing.T) {
	source, query, _ := ruleSource(t, "folded-syntax")
	said := ExplainQuery(source, query, engineSaid("SYN0002: Query operator expected. (line 1, position 16)"), DefenderTables())
	want := officeRule + ":2:8: the query failed: SYN0002: Query operator expected. (line 1, position 16 of the query)"
	if said != want {
		t.Errorf("said %q, want %q", said, want)
	}
}

func TestANameThatCannotBeResolvedIsPlacedWhereFirstWrittenWithTheNameMeant(t *testing.T) {
	source, query, _ := ruleSource(t, "misspelt-column")
	message := "SEM0100: 'where' operator: Failed to resolve scalar expression named 'FileNme'"
	said := ExplainQuery(source, query, engineSaid(message), DefenderTables())
	if want := officeRule + ":4:11: the query failed: " + message + "; did you mean FileName?"; said != want {
		t.Errorf("said %q, want %q", said, want)
	}
}

func TestAMisspeltTableIsOfferedTheTableMeant(t *testing.T) {
	source, query, _ := ruleSource(t, "misspelt-table")
	message := "SEM0100: Failed to resolve table or column expression named 'DeviceProcesEvents'"
	said := ExplainQuery(source, query, engineSaid(message), DefenderTables())
	if !strings.HasPrefix(said, officeRule+":3:3: ") || !strings.HasSuffix(said, "; did you mean DeviceProcessEvents?") {
		t.Errorf("said %q", said)
	}
}

func TestANameNotInTheQueryAndLikeNothingKnownIsSaidAtTheQuery(t *testing.T) {
	source, query, _ := ruleSource(t, "where")
	message := "SEM0100: Failed to resolve scalar expression named 'Zebra'"
	said := ExplainQuery(source, query, engineSaid(message), DefenderTables())
	if want := officeRule + ":2:8: the query failed: " + message; said != want {
		t.Errorf("said %q, want %q", said, want)
	}
}

// FileName is a DeviceProcessEvents column: the engine would refuse it only from another
// table, so offering FileName back would not help.
func TestANameKnownButNotHereIsPlacedWithNoOtherOffered(t *testing.T) {
	source, query, _ := ruleSource(t, "where")
	message := "SEM0100: Failed to resolve scalar expression named 'FileName'"
	said := ExplainQuery(source, query, engineSaid(message), DefenderTables())
	if want := officeRule + ":4:11: the query failed: " + message; said != want {
		t.Errorf("said %q, want %q", said, want)
	}
}

func TestANameIsFoundAsAWholeWordNotInsideAnother(t *testing.T) {
	source, query, _ := ruleSource(t, "whole-word")
	said := ExplainQuery(source, query, engineSaid("SEM0100: Failed to resolve scalar expression named 'FolderPath'"), DefenderTables())
	if !strings.HasPrefix(said, officeRule+":4:29: ") {
		t.Errorf("said %q", said)
	}
}

// A letter of any script beside a name makes it another name, and so does a $.
func TestAWordEndsAtAnythingThatIsNoLetterDigitOrDollar(t *testing.T) {
	for query, want := range map[string][2]int{
		"\u00e9Name Name\u00e9 $Name Name$ _Name Name9 \u0663Name x.Name": {1, 45},
		"Name": {1, 1}, "a\n\u00e9\u00e9 Name": {2, 4}, "(Name)": {1, 2}, "Name\u00b7": {1, 1},
	} {
		line, position, ok := firstWritten(query, "Name")
		if !ok || line != want[0] || position != want[1] {
			t.Errorf("%q: %d:%d, %v, want %v", query, line, position, ok, want)
		}
	}
	if _, _, ok := firstWritten("Names aName Name_", "Name"); ok {
		t.Error("found inside another name")
	}
}

func TestTheLineExclusionsAppendIsShownWithTheEnginesReason(t *testing.T) {
	source, _, _ := ruleSource(t, "literal")
	appended := `| where tolower(tostring(AccountUpn)) !in (@"svc@corp.example")`
	said := ExplainAppended(source, appended, engineSaid("SEM0100: Failed to resolve scalar expression named 'AccountUpn'"))
	want := officeRule + ":2:8: the query runs, but not with the line its exclusions append, " + appended +
		": SEM0100: Failed to resolve scalar expression named 'AccountUpn'"
	if said != want {
		t.Errorf("said %q, want %q", said, want)
	}
	// The place the engine names is in a line no file holds, so it is left out.
	said = ExplainAppended(source, appended, engineSaid("SYN0002: Query operator expected. (line 4, position 3)"))
	if !strings.HasSuffix(said, appended+": SYN0002: Query operator expected.") {
		t.Errorf("said %q", said)
	}
}

func TestTheReasonIsWhatTheEngineSaidAfterTheStatus(t *testing.T) {
	if reason := EngineReason(engineSaid("SYN0002: bad")); reason != "SYN0002: bad" {
		t.Errorf("reason %q", reason)
	}
	if reason := EngineReason(errs.APIf("the emulator is not answering")); reason != "the emulator is not answering" {
		t.Errorf("reason %q", reason)
	}
	// An error whose status is not the one its message names is said whole.
	other := errs.APIf("Kusto emulator: HTTP 500 Internal: busy")
	other.Status = 400
	if reason := EngineReason(other); reason != other.Message {
		t.Errorf("reason %q", reason)
	}
}
