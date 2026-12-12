package detections

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// golden reads a file the Python ldo wrote into testdata.
func golden(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// spans is tokens as the golden file writes them: the first letter of each one's kind, and
// the characters it runs from and to.
func spans(tokens []Token) string {
	written := make([]string, len(tokens))
	for index, token := range tokens {
		written[index] = token.Kind[:1] + strconv.Itoa(token.Start) + "-" + strconv.Itoa(token.End())
	}
	return strings.Join(written, " ")
}

// textsMatch reports what the tokens' spans do not say: that each one's text is the
// query's characters from its start to its end.
func textsMatch(query string, tokens []Token) bool {
	text := []rune(query)
	for _, token := range tokens {
		if token.End() > len(text) || string(text[token.Start:token.End()]) != token.Text {
			return false
		}
	}
	return true
}

// Every token, every note and every table of each query in testdata/continuous-queries.json
// is as the Python ldo reads it: real-looking rules over each shipped table, every operator
// and function, each form of string and comment, and text cut short or jumbled.
func TestQueriesAreReadAsThePythonReadsThem(t *testing.T) {
	var file struct {
		Queries []struct {
			Query      string
			Tokens     string
			Comments   string
			Notes      [][]any
			Referenced []string
			Required   []string
		}
	}
	golden(t, "continuous-queries.json", &file)
	if len(file.Queries) < 500 {
		t.Fatalf("only %d queries", len(file.Queries))
	}
	known := DefenderTables().Names()
	for index, want := range file.Queries {
		tokens, comments := ReadTokens(want.Query)
		if got := spans(tokens); got != want.Tokens || !textsMatch(want.Query, tokens) {
			t.Errorf("query %d %q: tokens\n got %s\nwant %s", index, want.Query, got, want.Tokens)
		}
		if got := spans(comments); got != want.Comments || !textsMatch(want.Query, comments) {
			t.Errorf("query %d %q: comments\n got %s\nwant %s", index, want.Query, got, want.Comments)
		}
		if got := notesText(ContinuousProblems(want.Query)); got != notesJSON(t, want.Notes) {
			t.Errorf("query %d %q: notes\n got %s\nwant %s", index, want.Query, got, notesJSON(t, want.Notes))
		}
		if got := Referenced(want.Query, known); !sameNames(got, want.Referenced) {
			t.Errorf("query %d %q: names %v, want %v", index, want.Query, got, want.Referenced)
		}
		if got := RequiredColumns(want.Query, known); !sameNames(got, want.Required) {
			t.Errorf("query %d %q: needs %v, want %v", index, want.Query, got, want.Required)
		}
	}
}

func notesText(notes []jsontext.Note) string {
	encoded, _ := json.Marshal(noteRows(notes))
	return string(encoded)
}

func notesJSON(t *testing.T, notes [][]any) string {
	t.Helper()
	if notes == nil {
		notes = [][]any{}
	}
	encoded, err := json.Marshal(notes)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func sameNames(found, wanted []string) bool {
	return (len(found) == 0 && len(wanted) == 0) || reflect.DeepEqual(found, wanted)
}

// What ReadTables gives for each file in testdata/tables-read.json, or says of it, is what
// the Python ldo does: the tables in order, and for text that is not JSON, Python's own
// words for why and where.
func TestTablesFilesAreReadAsThePythonReadsThem(t *testing.T) {
	var file struct {
		Files []struct {
			Text   string
			Tables [][]json.RawMessage
			Error  string
			Hint   *string
		}
	}
	golden(t, "tables-read.json", &file)
	if len(file.Files) < 200 {
		t.Fatalf("only %d files", len(file.Files))
	}
	path := filepath.Join(t.TempDir(), "tables.json")
	for index, want := range file.Files {
		if err := os.WriteFile(path, []byte(want.Text), 0o600); err != nil {
			t.Fatal(err)
		}
		found, err := ReadTables(path)
		if want.Error != "" {
			failure := errs.As(err)
			if failure == nil || failure.Kind != errs.Input {
				t.Errorf("file %d %q: %v, want the error %q", index, want.Text, err, want.Error)
				continue
			}
			hint := ""
			if want.Hint != nil {
				hint = *want.Hint
			}
			if got := strings.ReplaceAll(failure.Message, path, "PATH"); got != want.Error || failure.Hint != hint {
				t.Errorf("file %d %q:\n got %q (%q)\nwant %q (%q)", index, want.Text, got, failure.Hint, want.Error, hint)
			}
			continue
		}
		if err != nil {
			t.Errorf("file %d %q: %v", index, want.Text, err)
			continue
		}
		if got, wanted := tablesText(found), rawText(t, want.Tables); got != wanted {
			t.Errorf("file %d %q:\n got %s\nwant %s", index, want.Text, got, wanted)
		}
	}
}

// tablesText is tables as the golden file writes them: [[name, [[column, type], ...]], ...].
func tablesText(tables Tables) string {
	rows := []any{}
	for _, table := range tables {
		columns := []any{}
		for _, column := range table.Columns {
			columns = append(columns, []string{column.Name, column.Type})
		}
		rows = append(rows, []any{table.Name, columns})
	}
	encoded, _ := json.Marshal(rows)
	return string(encoded)
}

func rawText(t *testing.T, raw any) string {
	t.Helper()
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded == nil {
		decoded = []any{}
	}
	encoded, _ = json.Marshal(decoded)
	return string(encoded)
}

// Where each query in testdata/query-errors.json is in its file, and what is said of each
// error the engine gave for it, is what the Python ldo finds and says.
func TestQueryErrorsAreExplainedAsThePythonExplainsThem(t *testing.T) {
	var file struct {
		Extra   map[string]any
		Sources []struct {
			Text   string
			Line   int
			Column int
			Query  string
			Block  []int
			Places [][]json.RawMessage
			Errors []struct {
				Message  string
				Status   int
				Explain  string
				Appended string
				Reason   string
			}
		}
	}
	golden(t, "query-errors.json", &file)
	if len(file.Sources) < 40 {
		t.Fatalf("only %d sources", len(file.Sources))
	}
	extra, err := ParseTables(file.Extra, "extra")
	if err != nil {
		t.Fatal(err)
	}
	known := DefenderTables().With(extra)
	for index, want := range file.Sources {
		source := SourceOf("rule.yaml", want.Text, want.Line, want.Column, want.Query)
		var block []int
		if source.Block != nil {
			block = []int{source.Block.Header, source.Block.Indent}
		}
		if !reflect.DeepEqual(block, want.Block) {
			t.Errorf("source %d %q: block %v, want %v", index, want.Text, block, want.Block)
		}
		for _, place := range want.Places {
			var line, position int
			var wanted []int
			_ = json.Unmarshal(place[0], &line)
			_ = json.Unmarshal(place[1], &position)
			_ = json.Unmarshal(place[2], &wanted)
			found := []int{}
			if fileLine, fileColumn, ok := source.Place(want.Query, line, position); ok {
				found = []int{fileLine, fileColumn}
			}
			if !reflect.DeepEqual(found, wanted) {
				t.Errorf("source %d %q: place(%d, %d) = %v, want %v", index, want.Text, line, position, found, wanted)
			}
		}
		for _, said := range want.Errors {
			failure := &errs.Error{Kind: errs.API, Message: said.Message, Status: said.Status}
			if got := ExplainQuery(source, want.Query, failure, known); got != said.Explain {
				t.Errorf("source %d, %q:\n got %q\nwant %q", index, said.Message, got, said.Explain)
			}
			if got := ExplainAppended(source, `| where tolower(tostring(A)) !in (@"x")`, failure); got != said.Appended {
				t.Errorf("source %d, %q appended:\n got %q\nwant %q", index, said.Message, got, said.Appended)
			}
			if got := EngineReason(failure); got != said.Reason {
				t.Errorf("source %d, %q: reason %q, want %q", index, said.Message, got, said.Reason)
			}
		}
	}
}
