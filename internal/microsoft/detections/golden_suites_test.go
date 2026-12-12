package detections

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

// asJSON is value as JSON, to compare what was found with what a golden file holds.
func asJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// listOf is names as a list that is never null in JSON.
func listOf(names []string) []string {
	return append([]string{}, names...)
}

// The notes of each query in testdata/action-types.json are those the Python ldo gives it:
// every operator, each form of string, values in the wrong case, misspelt, and unknown.
// And each file of action types there is read, or refused, as the Python does.
func TestActionTypesAreCheckedAsThePythonChecksThem(t *testing.T) {
	var file struct {
		Listed any
		Files  []struct {
			Name   string
			Text   string
			Listed map[string][]string
			Error  string
			Hint   *string
		}
		Queries []struct {
			Query string
			Notes [][]any
		}
	}
	golden(t, "action-types.json", &file)
	if len(file.Queries) < 300 || len(file.Files) < 20 {
		t.Fatalf("only %d queries and %d files", len(file.Queries), len(file.Files))
	}
	listed, err := ParseActionTypes(file.Listed, "the golden file")
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range file.Queries {
		if got := notesText(ActionTypeProblems(want.Query, listed)); got != notesJSON(t, want.Notes) {
			t.Errorf("query %d %q:\n got %s\nwant %s", index, want.Query, got, notesJSON(t, want.Notes))
		}
	}
	for _, want := range file.Files {
		path := written(t, want.Name, want.Text)
		found, err := ReadActionTypes([]string{path})
		if want.Error == "" {
			if err != nil || !reflect.DeepEqual(map[string][]string(found), want.Listed) {
				t.Errorf("%s: %v, %v, want %v", want.Name, found, err, want.Listed)
			}
			continue
		}
		hint := ""
		if want.Hint != nil {
			hint = *want.Hint
		}
		if !errs.Is(err, errs.Input) || strings.ReplaceAll(err.Error(), path, "PATH") != want.Error || errs.HintOf(err) != hint {
			t.Errorf("%s:\n got %v (%q)\nwant %s (%q)", want.Name, err, errs.HintOf(err), want.Error, hint)
		}
	}
}

// placedNotes is the notes of one file, as a golden file writes them: every one must be
// of the file at path.
func placedNotes(t *testing.T, path string, found []FileNote) string {
	t.Helper()
	notes := []jsontext.Note{}
	for _, placed := range found {
		if placed.Path != path {
			t.Errorf("a note of %s, where the file is %s", placed.Path, path)
		}
		notes = append(notes, placed.Note)
	}
	return notesText(notes)
}

// Each file of testdata/exclusion-files.json is read as the Python ldo reads it: every
// note with its place, each entry, and for each rule on each day the very line appended
// to its query, with what the check says of the file then.
func TestExclusionFilesAreReadAsThePythonReadsThem(t *testing.T) {
	var file struct {
		Rules []struct {
			File    string
			Text    string
			Names   []string
			Columns map[string][]string
		}
		Files []struct {
			Text       string
			Notes      [][]any
			Exclusions [][]any
			Days       map[string]struct {
				Active int
				Lines  []string
				Check  [][]any
			}
		}
	}
	golden(t, "exclusion-files.json", &file)
	if len(file.Files) < 150 || len(file.Rules) < 10 {
		t.Fatalf("only %d files and %d rules", len(file.Files), len(file.Rules))
	}
	folder := t.TempDir()
	rules := []RuleFile{}
	for _, want := range file.Rules {
		path := filepath.Join(folder, "rules", filepath.FromSlash(want.File))
		writeFile(t, path, want.Text)
		rule := RuleFile{path, CheckFile(path, nil).Spec}
		if names := RuleNames(path, rule.Spec); !reflect.DeepEqual(names, want.Names) {
			t.Errorf("%s is named %v, want %v", want.File, names, want.Names)
		}
		if columns := EntityColumns(rule.Spec); asJSON(t, columns) != asJSON(t, want.Columns) {
			t.Errorf("%s maps %v, want %v", want.File, columns, want.Columns)
		}
		rules = append(rules, rule)
	}
	path := filepath.Join(folder, "exclusions.yaml")
	for index, want := range file.Files {
		writeFile(t, path, want.Text)
		loaded := ReadExclusions([]string{path})
		if got := placedNotes(t, path, loaded.Notes); got != notesJSON(t, want.Notes) {
			t.Errorf("file %d %q: notes\n got %s\nwant %s", index, want.Text, got, notesJSON(t, want.Notes))
		}
		entries := [][]any{}
		for _, entry := range loaded.Exclusions {
			entries = append(entries, []any{entry.Kind, listOf(entry.Values), listOf(entry.Rules), entry.Reason, entry.Expires.Format(dateLayout),
				entry.Ticket, listOf(entry.Columns)})
		}
		if got, wanted := asJSON(t, entries), asJSON(t, append([][]any{}, want.Exclusions...)); got != wanted {
			t.Errorf("file %d %q: entries\n got %s\nwant %s", index, want.Text, got, wanted)
		}
		for today, then := range want.Days {
			day, isDate := dateOf(today)
			if !isDate {
				t.Fatalf("%s is no date", today)
			}
			if active := len(ActiveExclusions(loaded.Exclusions, day)); active != then.Active {
				t.Errorf("file %d %q on %s: %d in force, want %d", index, want.Text, today, active, then.Active)
			}
			for number, rule := range rules {
				line := ExclusionsWhere(RuleNames(rule.Path, rule.Spec), EntityColumns(rule.Spec), loaded.Exclusions, day)
				if line != then.Lines[number] {
					t.Errorf("file %d %q on %s, rule %s:\n got %s\nwant %s", index, want.Text, today, file.Rules[number].File, line, then.Lines[number])
				}
			}
			if got := placedNotes(t, path, CheckExclusions(loaded, rules, day)); got != notesJSON(t, then.Check) {
				t.Errorf("file %d %q on %s: check\n got %s\nwant %s", index, want.Text, today, got, notesJSON(t, then.Check))
			}
		}
	}
}

// answering is the fake engine answering in one of the ways testdata/test-runs.json names.
func answering(mode string) *kustofake.Fake {
	counted := func(_ string, tables kustofake.Tables) httpfake.Reply {
		rows := [][]any{}
		for _, held := range tables {
			for number := range held {
				rows = append(rows, []any{number})
			}
		}
		return kustofake.Result([]string{"Timestamp", "ReportId", "DeviceId", "DeviceName", "AccountUpn"}, rows)
	}
	loaded := func(tables kustofake.Tables) bool {
		for _, held := range tables {
			if len(held) > 0 {
				return true
			}
		}
		return false
	}
	fake := kustofake.New(nil)
	switch name, isName := strings.CutPrefix(mode, "name:"); {
	case isName:
		fake.Answer = func(string, kustofake.Tables) httpfake.Reply {
			return kustofake.KustoError("SEM0100", "'where' operator: Failed to resolve scalar expression named '"+name+"'")
		}
	case mode == "rare":
		fake.Answer = kustofake.RareParents
	case mode == "count":
		fake.Answer = counted
	case mode == "syntax":
		fake.Answer = refusing("SYN0002", "Query operator expected.", 2, 3)
	case mode == "in":
		fake.Answer = func(query string, tables kustofake.Tables) httpfake.Reply {
			if strings.Contains(query, "!in") {
				return kustofake.KustoError("SEM0100", "Failed to resolve scalar expression named 'DeviceId'")
			}
			return counted(query, tables)
		}
	case mode == "rows":
		fake.Answer = func(_ string, tables kustofake.Tables) httpfake.Reply {
			if loaded(tables) {
				return kustofake.KustoErrorAt("SEM0001", "division by zero", 4, 12)
			}
			return kustofake.Result([]string{"Timestamp"}, nil)
		}
	case mode == "ingest":
		fake.Refuse(".ingest", kustofake.KustoError("BadRequest_InvalidData", "cannot parse the row"))
	case mode == "gone":
		fake.Refuse(".clear", httpfake.Reply{Err: errors.New("gone")})
	}
	return fake
}

// goldenSuite is one rule and its tests in testdata/test-runs.json, with what the Python
// ldo reads in them and how each run of them goes.
type goldenSuite struct {
	Name     string
	Rule     string
	Tests    *string
	Hunt     bool
	Tables   bool
	Excluded bool
	Read     any
	Runs     map[string]struct {
		Results [][]any
		Raised  json.RawMessage
		Log     [][]string
	}
}

// laidOut is a suite's files written under folder, loaded as the golden file says.
type laidOut struct {
	rule, tests, folder string
	known               Tables
	suite               []RuleTests
}

// placed is text with the suite's paths written as the golden file writes them.
func (l laidOut) placed(text string) string {
	return strings.NewReplacer(l.rule, "RULE", l.tests, "TESTS", l.folder, "FOLDER").Replace(text)
}

func layOut(t *testing.T, folder string, want goldenSuite, tables, excluded string) laidOut {
	t.Helper()
	laid := laidOut{
		rule: filepath.Join(folder, "rules", want.Name+".yaml"), folder: filepath.Join(folder, "tests"),
		tests: filepath.Join(folder, "tests", want.Name+".yaml"), known: DefenderTables(),
	}
	writeFile(t, laid.rule, want.Rule)
	writeFile(t, filepath.Join(laid.folder, ".keep"), "")
	if want.Tests != nil {
		writeFile(t, laid.tests, *want.Tests)
	}
	options := LoadOptions{Today: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)}
	if want.Hunt {
		options.Kind = HuntTests
	}
	if want.Tables {
		path := filepath.Join(folder, "tables.json")
		writeFile(t, path, tables)
		own, err := ReadTables(path)
		if err != nil {
			t.Fatal(err)
		}
		laid.known = laid.known.With(own)
	}
	if want.Excluded {
		path := filepath.Join(folder, "exclusions.yaml")
		writeFile(t, path, excluded)
		options.Excluded = ReadExclusions([]string{path}).Exclusions
	}
	suite, err := LoadTests([]string{laid.rule}, laid.folder, laid.known, options)
	if err != nil || len(suite) != 1 {
		t.Fatalf("%s: %d rules, %v", want.Name, len(suite), err)
	}
	laid.suite = suite
	return laid
}

// readAs is a rule and its tests as the golden file writes what was read of them.
func (l laidOut) readAs(now time.Time) map[string]any {
	rule := l.suite[0]
	var source any
	if rule.Source != nil {
		var block any
		if rule.Source.Block != nil {
			block = []int{rule.Source.Block.Header, rule.Source.Block.Indent}
		}
		source = []any{rule.Source.Line, rule.Source.Column, block}
	}
	problems, cases := []string{}, []any{}
	for _, problem := range rule.Problems {
		problems = append(problems, l.placed(problem))
	}
	for _, found := range rule.Cases {
		loaded := []any{}
		for _, table := range found.Rows {
			rows := []string{}
			for _, row := range table.Rows {
				rows = append(rows, jsontext.Dumps(ingested(row, now), 0))
			}
			loaded = append(loaded, []any{table.Table, rows})
		}
		cases = append(cases, []any{found.Name, found.Expect, orNull(found.Count), listOf(found.Columns), loaded})
	}
	return map[string]any{
		"query": rule.Query, "excluded": rule.Excluded, "mapped": listOf(rule.Mapped), "source": source, "problems": problems, "cases": cases,
	}
}

// orNull is a case's count as a golden file writes it: null for none.
func orNull(count json.Number) any {
	if count == "" {
		return nil
	}
	return count
}

// sentAs is what a run sent the engine, as the golden file writes it.
func (l laidOut) sentAs(fake *httpfake.Transport) [][]string {
	rule, sent, database := l.suite[0], [][]string{}, ""
	for index, seen := range fake.Seen() {
		var body struct {
			Database string `json:"db"`
			Text     string `json:"csl"`
		}
		_ = json.Unmarshal([]byte(seen.Body), &body)
		if index == 0 {
			database = strings.Fields(body.Text)[2]
		}
		text := strings.ReplaceAll(body.Text, database, "DB")
		switch {
		case strings.HasPrefix(text, ".create tables "):
			text = fmt.Sprintf(".create tables sha256:%x", sha256.Sum256([]byte(text)))
		case text == rule.Query:
			text = "QUERY"
		case text == rule.Written:
			text = "WRITTEN"
		}
		sent = append(sent, []string{filepath.Base(seen.URL.Path), strings.ReplaceAll(body.Database, database, "DB"), text})
	}
	return sent
}

// Each rule and hunt of testdata/test-runs.json, with its tests, is read as the Python ldo
// reads it, and run as the Python runs it: the same commands and queries sent to the
// engine in the same order, and the same result of every case, however the engine answers.
func TestSuitesAreReadAndRunAsThePythonDoes(t *testing.T) {
	var file struct {
		Tables     string
		Exclusions string
		Now        time.Time
		Suites     []goldenSuite
	}
	// Its numbers are read as they are written: a case may expect more rows than a float holds.
	data, err := os.ReadFile(filepath.Join("testdata", "test-runs.json"))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&file); err != nil {
		t.Fatal(err)
	}
	if len(file.Suites) < 100 {
		t.Fatalf("only %d suites", len(file.Suites))
	}
	root := t.TempDir()
	for index, want := range file.Suites {
		laid := layOut(t, filepath.Join(root, fmt.Sprint(index)), want, file.Tables, file.Exclusions)
		if got, wanted := asJSON(t, laid.readAs(file.Now)), asJSON(t, want.Read); got != wanted {
			t.Errorf("suite %d: read\n got %s\nwant %s", index, got, wanted)
		}
		for mode, run := range want.Runs {
			emulator, transport := emulatorOver(t, answering(mode).Handler)
			results, err := RunTests(context.Background(), emulator, laid.suite, laid.known, file.Now)
			if got, wanted := asJSON(t, laid.sentAs(transport)), asJSON(t, run.Log); got != wanted {
				t.Errorf("suite %d, %s: sent\n got %s\nwant %s", index, mode, got, wanted)
			}
			if run.Raised != nil {
				if failure := errs.As(err); failure == nil || failure.Kind != errs.API || fmt.Sprint(failure.Status) != strings.Replace(string(run.Raised), "null", "0", 1) {
					t.Errorf("suite %d, %s: %v, want the engine to stop answering (%s)", index, mode, err, run.Raised)
				}
				continue
			}
			rows := [][]any{}
			for _, result := range results {
				var returned any
				if result.Ran {
					returned = result.Rows
				}
				rows = append(rows, []any{result.Rule, result.Case, result.Expect, orNull(result.Count), returned, result.Passed, laid.placed(result.Detail)})
			}
			if got, wanted := asJSON(t, rows), asJSON(t, run.Results); err != nil || got != wanted {
				t.Errorf("suite %d, %s: %v\n got %s\nwant %s", index, mode, err, got, wanted)
			}
		}
	}
}
