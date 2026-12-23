package detections

// Test custom detection rules offline: run each rule's query in the Kusto emulator against
// the rows its test file gives, and check it alerts, or stays quiet, as each case says.
//
// A rule is a YAML file in the layout of terraform-msgraph-xdr-custom-detection-rules. Its
// tests are a YAML file of the same name anywhere under the tests folder: Terraform names
// a rule by its file name, so the names are unique:
//
//	cases:
//	  - name: Word launches encoded PowerShell
//	    expect: alert              # or no_alert
//	    count: 1                   # optional: exactly this many rows
//	    rows:
//	      DeviceProcessEvents:
//	        - Timestamp: -10m      # ten minutes before the run; or now, or a time and zone
//	          FileName: powershell.exe
//
// A case may also have a description, saying why it should or should not alert. A column a
// row leaves out is empty. Each value is checked against its column's type first, since
// the engine would quietly store a value of the wrong type as empty.
//
// Each case runs alone, on its own rows. Besides alerting or not, a case passes only when
// the query's result has the columns Defender needs to raise the alert (RequiredColumns)
// and every column the rule maps (MappedColumns).
//
// Given exclusions (ReadExclusions), each rule's query runs as it is deployed: with the
// where those in force append to it, so a case shows whether an exclusion leaves out an
// alert it should not.
//
// So:
//
//	known := DefenderTables()
//	rules, err := FindRules([]string{"rules"}, "")
//	suite, err := LoadTests(rules, "tests", known, LoadOptions{})
//	emulator, err := NewKustoEmulator(DefaultEngine, nil)
//	results, err := RunTests(ctx, emulator, suite, known, time.Now())
//	for _, result := range results {
//		fmt.Println(result.Rule, result.Case, result.Passed, result.Detail)
//	}

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	// ExpectAlert and ExpectNoAlert are what a rule's case expects of it.
	ExpectAlert   = "alert"
	ExpectNoAlert = "no_alert"
	// ExpectRows and ExpectNoRows are what a hunt's case expects of it.
	ExpectRows   = "rows"
	ExpectNoRows = "no_rows"
)

var (
	// TestSuffixes is how a rule's file, and a test file, may end.
	TestSuffixes = []string{".yaml", ".yml"}
	// CaseKeys is the keys a rule's case may have, HuntCaseKeys a hunt's, and QueryCaseKeys
	// those of a query with inputs of its own.
	CaseKeys      = []string{"name", "description", "expect", "count", "rows"}
	HuntCaseKeys  = []string{"name", "description", "expect", "count", "columns", "rows"}
	QueryCaseKeys = append(slices.Clone(HuntCaseKeys), "inputs", "output")
)

// TestKind is what the files under test are: detection rules, whose result must let
// Defender raise an alert, or hunting queries, which only return rows. Each case expects
// Found or Nothing; Alerts says whether Defender's alert columns and the columns a rule
// maps are required of the result, Columns whether a case may say which columns the result
// must have, and Inputs whether it may also give the query's inputs, and rows the result
// must hold.
type TestKind struct {
	Noun    string
	Found   string
	Nothing string
	Alerts  bool
	Columns bool
	Inputs  bool
	// NamedBy is why two files of one name cannot both be tested.
	NamedBy string
	// Counted is what a case's count counts.
	Counted string
	// Plural is the noun for more than one, when adding an s will not do.
	Plural string
}

// Nouns is the noun for more than one.
func (k TestKind) Nouns() string {
	if k.Plural != "" {
		return k.Plural
	}
	return k.Noun + "s"
}

// CaseKeys is the keys a case of this kind may have.
func (k TestKind) CaseKeys() []string {
	switch {
	case k.Inputs:
		return QueryCaseKeys
	case k.Columns:
		return HuntCaseKeys
	}
	return CaseKeys
}

var (
	// DetectionTests is the tests of detection rules.
	DetectionTests = TestKind{
		Noun: "rule", Found: ExpectAlert, Nothing: ExpectNoAlert, Alerts: true,
		NamedBy: "Terraform names a rule by its file name",
		Counted: "how many rows the alert has",
	}
	// HuntTests is the tests of hunting queries.
	HuntTests = TestKind{
		Noun: "hunt", Found: ExpectRows, Nothing: ExpectNoRows, Columns: true,
		NamedBy: "a hunt's tests are found by its file name",
		Counted: "how many rows the hunt returns",
	}
)

// TableRows is the rows a case gives one table, each a map from a column's name to its
// value, as Typed took it.
type TableRows struct {
	Table string
	Rows  []yamltext.Ordered
}

// Case is one test of a rule: what it should do, and the rows, by table, it runs on. Count
// is how many rows it expects, a whole number of 1 or more in decimal digits, however many
// the file gives it (a message shows it as it is), and empty when the case does not say;
// Columns are those a hunt's result must have, and Output rows the result must hold, each
// matched on the columns it gives. Inputs are values for a query's {{Name}} placeholders,
// as text, and Query the query with them filled, when the case runs one of its own.
type Case struct {
	Name    string
	Expect  string
	Count   json.Number
	Rows    []TableRows
	Columns []string
	Inputs  yamltext.Ordered
	Output  []yamltext.Ordered
	Query   string
}

// RuleTests is a rule (or a hunt) and its tests, as read: Problems says what is wrong with
// either, each on its own, and the cases are those that could be read. Tests is the test
// file, when there is one; Source is where the query is in the rule's file, Written the
// query as it is there, and Query the one that runs: with Excluded, the line its
// exclusions append.
type RuleTests struct {
	Name     string
	Path     string
	Kind     TestKind
	Tests    string
	Query    string
	Written  string
	Source   *QuerySource
	Mapped   []string
	Excluded string
	Cases    []Case
	Problems []string
}

// CaseResult is how a case went: Count is the case's own, Rows is how many the query
// returned, when it Ran, and Detail says why it failed. A problem with a rule or its tests
// is a result with no case.
type CaseResult struct {
	Rule   string
	Case   string
	Expect string
	Count  json.Number
	Rows   int
	Ran    bool
	Passed bool
	Detail string
}

// FindRules is the files paths name: each file given, and every YAML file under each
// folder. what names them, for the error when one is not there ("" is rule files).
func FindRules(paths []string, what string) ([]string, error) {
	if what == "" {
		what = "rule files"
	}
	found, seen := []string{}, map[string]bool{}
	for _, path := range pathlib.Texts(paths) {
		under := []string{path}
		switch {
		case pathlib.IsFolder(path):
			under = yamlFiles(path)
		case !pathlib.IsFile(path):
			return nil, errs.Inputf("%s does not exist", path).WithHint("name %s or a folder of them", what)
		}
		for _, file := range under {
			if !seen[file] {
				seen[file] = true
				found = append(found, file)
			}
		}
	}
	return found, nil
}

// FindTests is every test file under folder, by the name of the rule it tests (its file
// name).
func FindTests(folder string) (map[string][]string, error) {
	folder = pathlib.Text(folder)
	if !pathlib.IsFolder(folder) {
		return nil, errs.Inputf("there is no tests folder %s", folder).
			WithHint("give the folder holding the rules' tests with --tests")
	}
	found := map[string][]string{}
	for _, path := range yamlFiles(folder) {
		found[pathlib.Stem(path)] = append(found[pathlib.Stem(path)], path)
	}
	return found, nil
}

// yamlFiles is every YAML file under folder, in order. A link to a file is one, and a link
// to a folder is not followed.
func yamlFiles(folder string) []string {
	found := []string{}
	for _, path := range pathlib.Under(folder) {
		if slices.Contains(TestSuffixes, pathlib.Suffix(path)) && pathlib.IsFile(path) {
			found = append(found, path)
		}
	}
	pathlib.Sort(found)
	return found
}

// LoadOptions is what LoadTests reads besides the rules and their tests.
type LoadOptions struct {
	// Cases keeps only the cases of these names, when there are any.
	Cases []string
	// Kind says whether the files are detection rules (as its zero value does) or hunts.
	Kind TestKind
	// Excluded is the exclusions a rule's query runs with: those in force on the day Today
	// is in (by its own zone: give a time in UTC), which must then be given.
	Excluded []Exclusion
	Today    time.Time
}

// LoadTests is each rule in rulePaths with its tests from testsFolder, read and checked
// against the tables known. The error is an Input error when there is no tests folder or
// a test file cannot be read.
func LoadTests(rulePaths []string, testsFolder string, known Tables, options LoadOptions) ([]RuleTests, error) {
	if len(options.Excluded) > 0 && options.Today.IsZero() {
		return nil, errors.New("give today with the exclusions, to know which are in force")
	}
	if options.Kind == (TestKind{}) {
		options.Kind = DetectionTests
	}
	rulePaths, testsFolder = pathlib.Texts(rulePaths), pathlib.Text(testsFolder)
	tests, err := FindTests(testsFolder)
	if err != nil {
		return nil, err
	}
	names := map[string]int{}
	for _, path := range rulePaths {
		names[pathlib.Stem(path)]++
	}
	suite := []RuleTests{}
	for _, path := range rulePaths {
		rule := RuleTests{Name: pathlib.Stem(path), Path: path, Kind: options.Kind, Mapped: []string{}, Cases: []Case{}, Problems: []string{}}
		if names[rule.Name] > 1 {
			rule.Problems = append(rule.Problems, fmt.Sprintf("%s: another %s file is named %s too, and %s",
				path, rule.Kind.Noun, rule.Name, rule.Kind.NamedBy))
		}
		readRule(&rule, options.Excluded, options.Today)
		if err := ReadTests(&rule, tests[rule.Name], testsFolder, known, options.Cases); err != nil {
			return nil, err
		}
		suite = append(suite, rule)
	}
	return suite, nil
}

func readRule(rule *RuleTests, excluded []Exclusion, today time.Time) {
	file, err := textfiles.Read(rule.Path)
	if err != nil {
		rule.Problems = append(rule.Problems, fmt.Sprintf("%s: %v", rule.Path, err))
		return
	}
	scanned := yamlreader.Scan(file.Text)
	if scanned.Err != nil || scanned.Places == nil {
		rule.Problems = append(rule.Problems, fmt.Sprintf("%s: %v", rule.Path, scanned.Err))
		return
	}
	spec := mapping(scanned.Documents[0])
	query, _ := valueOf(spec, "query").(string)
	if trimSpace(query) == "" {
		rule.Problems = append(rule.Problems, fmt.Sprintf("%s: the %s has no query", rule.Path, rule.Kind.Noun))
		return
	}
	rule.Query, rule.Written = query, query
	line, column := scanned.Places.At(0, value.Path{"query"}, false)
	source := SourceOf(rule.Path, file.Text, line, column, query)
	rule.Source = &source
	if rule.Kind.Alerts {
		rule.Mapped = MappedColumns(spec)
		rule.Excluded = ExclusionsWhere(RuleNames(rule.Path, spec), EntityColumns(spec), excluded, today)
		rule.Query = ApplyExclusions(query, rule.Excluded)
	}
}

// MappedColumns is the result columns a rule names: each ..._column value, in its alert's
// entity mappings and its automated actions, and the columns its custom details show.
func MappedColumns(spec yamltext.Ordered) []string {
	found := addColumns(spec, []string{})
	for _, detail := range mapping(valueOf(mapping(valueOf(spec, "alert")), "custom_details")) {
		if column, isString := detail.Value.(string); isString && !slices.Contains(found, column) {
			found = append(found, column)
		}
	}
	return found
}

func addColumns(held any, found []string) []string {
	switch inside := held.(type) {
	case yamltext.Ordered:
		for _, pair := range inside {
			column, isString := pair.Value.(string)
			switch {
			case !strings.HasSuffix(pair.Key, "_column") || !isString:
				found = addColumns(pair.Value, found)
			case !slices.Contains(found, column):
				found = append(found, column)
			}
		}
	case []any:
		for _, item := range inside {
			found = addColumns(item, found)
		}
	}
	return found
}

// ReadTests reads rule's tests from paths, the test files under folder named for it (there
// should be one), checking their rows against the tables known; with cases, it keeps only
// the cases of those names. What is wrong is noted on the rule: the error is an Input
// error when the test file cannot be read at all.
func ReadTests(rule *RuleTests, paths []string, folder string, known Tables, cases []string) error {
	if err := readTestFile(rule, paths, folder, known); err != nil {
		return err
	}
	if len(cases) > 0 {
		rule.Cases = slices.DeleteFunc(rule.Cases, func(found Case) bool { return !slices.Contains(cases, found.Name) })
	}
	return nil
}

func readTestFile(rule *RuleTests, paths []string, folder string, known Tables) error {
	switch {
	case len(paths) == 0:
		rule.Problems = append(rule.Problems, fmt.Sprintf("%s: no tests; write %s.yaml in %s or a folder under it",
			rule.Path, rule.Name, folder))
		return nil
	case len(paths) > 1:
		rule.Problems = append(rule.Problems, fmt.Sprintf("%s: %d test files are named for it: %s",
			rule.Path, len(paths), strings.Join(paths, ", ")))
		return nil
	}
	rule.Tests = paths[0]
	file, err := textfiles.Read(paths[0])
	if err != nil {
		return err
	}
	reader := &testFile{path: paths[0], known: known, kind: rule.Kind, scan: yamlreader.Scan(file.Text)}
	rule.Cases = reader.cases()
	rule.Problems = append(rule.Problems, reader.problems...)
	return nil
}

// testFile reads one test file, saying where each problem in it is.
type testFile struct {
	path     string
	known    Tables
	kind     TestKind
	problems []string
	scan     yamlreader.Scanned
}

// cases is the cases that could be read, each problem with the rest noted.
func (f *testFile) cases() []Case {
	found := []Case{}
	if f.scan.Err != nil {
		f.problems = append(f.problems, fmt.Sprintf("%s: %v", f.path, f.scan.Err))
		return found
	}
	document, _ := objectOf(f.scan.Documents[0])
	raw, _ := valueOf(document, "cases").([]any)
	if len(raw) == 0 {
		f.problem(value.Path{}, "a test file is a map with a list of cases", false)
		return found
	}
	for _, key := range document.Keys() {
		if key != "cases" {
			f.problem(value.Path{key}, key+" is not a test file's key: it holds cases", true)
		}
	}
	for index, item := range raw {
		if read, usable := f.readCase(index, item); usable {
			found = append(found, read)
		}
	}
	f.noRepeats(raw)
	return found
}

func (f *testFile) noRepeats(raw []any) {
	names := map[string]int{}
	for _, item := range raw {
		if name, isString := valueOf(mapping(item), "name").(string); isString {
			names[name]++
		}
	}
	for index, item := range raw {
		if name, isString := valueOf(mapping(item), "name").(string); isString && names[name] > 1 {
			f.problem(value.Path{"cases", index, "name"}, "another case is named "+util.PythonRepr(name)+" too", false)
		}
	}
}

func (f *testFile) readCase(index int, found any) (Case, bool) {
	where := value.Path{"cases", index}
	raw, isObject := objectOf(found)
	if !isObject {
		f.problem(where, "a case is a map with a name, expect and rows", false)
		return Case{}, false
	}
	before := len(f.problems)
	f.caseKeys(where, raw)
	name := valueOf(raw, "name")
	if !isText(name) {
		f.problem(where, "a case needs a name", false)
	}
	expect := f.expect(where, raw)
	count := f.count(where, raw, expect)
	columns := f.columns(where.With("columns"), valueOf(raw, "columns"))
	rows := f.tables(where.With("rows"), valueOf(raw, "rows"))
	inputs := f.inputs(where.With("inputs"), valueOf(raw, "inputs"))
	output := f.output(where.With("output"), valueOf(raw, "output"), expect)
	if len(f.problems) > before {
		return Case{}, false
	}
	return Case{Name: name.(string), Expect: expect, Count: count, Rows: rows, Columns: columns, Inputs: inputs, Output: output}, true
}

func (f *testFile) expect(where value.Path, raw yamltext.Ordered) string {
	expect, _ := valueOf(raw, "expect").(string)
	if expect != f.kind.Found && expect != f.kind.Nothing {
		f.problem(where.With("expect"), "expect is "+f.kind.Found+" or "+f.kind.Nothing, false)
	}
	return expect
}

func (f *testFile) caseKeys(where value.Path, raw yamltext.Ordered) {
	keys := f.kind.CaseKeys()
	for _, key := range raw.Keys() {
		if !slices.Contains(keys, key) {
			f.problem(where.With(key), key+" is not a case's key"+meant(key, keys), true)
		}
	}
}

// meant is the name word was most likely meant to be, as a message asks it, or nothing.
func meant(word string, names []string) string {
	if guess, found := util.Closest(word, names); found && guess != "" {
		return "; did you mean " + guess + "?"
	}
	return ""
}

func (f *testFile) count(where value.Path, raw yamltext.Ordered, expect string) json.Number {
	held := valueOf(raw, "count")
	if held == nil {
		return ""
	}
	count, isWhole := value.Big(held)
	if !isWhole || count.Sign() < 1 {
		f.problem(where.With("count"), "count is "+f.kind.Counted+": 1 or more", false)
		return ""
	}
	if expect != f.kind.Found {
		f.problem(where.With("count"), "count goes with expect: "+f.kind.Found, false)
	}
	// In decimal digits, however it was written (0x10 is 16) and however many it has.
	return json.Number(count.String())
}

// columns is the columns a hunt's case says its result must have.
func (f *testFile) columns(where value.Path, raw any) []string {
	found := []string{}
	if raw == nil || !f.kind.Columns {
		return found
	}
	listed, _ := raw.([]any)
	for _, item := range listed {
		if !isText(item) {
			listed = nil
			break
		}
		found = append(found, item.(string))
	}
	if len(listed) == 0 {
		f.problem(where, "columns is a list of the columns the result must have", false)
		return []string{}
	}
	return found
}

// inputs is the values a case gives a query's inputs, each as text: a number or true or
// false as it is written.
func (f *testFile) inputs(where value.Path, raw any) yamltext.Ordered {
	if raw == nil {
		return nil
	}
	given, isObject := objectOf(raw)
	if !isObject {
		f.problem(where, "inputs is a map from an input's name to its value", false)
		return nil
	}
	found := yamltext.Ordered{}
	for _, pair := range given {
		text, isScalar := InputText(pair.Value)
		if !isScalar {
			f.problem(where.With(pair.Key), pair.Key+" is a value written as text or a number", false)
			continue
		}
		found = append(found, yamltext.Pair{Key: pair.Key, Value: text})
	}
	return found
}

// InputText is a value for a query's input as the text that fills it, a number or true or
// false as it is written, and whether it is one that can be.
func InputText(held any) (string, bool) {
	switch v := held.(type) {
	case bool:
		return strconv.FormatBool(v), true
	case string:
		return v, true
	}
	return pytext.Repr(held), value.IsNumber(held)
}

// output is the rows a case says the result must hold, each matched on the columns it
// gives.
func (f *testFile) output(where value.Path, raw any, expect string) []yamltext.Ordered {
	if raw == nil {
		return nil
	}
	listed, _ := raw.([]any)
	found := []yamltext.Ordered{}
	for _, item := range listed {
		if row := mapping(item); len(row) > 0 {
			found = append(found, row)
		}
	}
	if len(listed) == 0 || len(found) != len(listed) {
		f.problem(where, "output is a list of rows, each the columns it must match", false)
		return nil
	}
	if expect != f.kind.Found {
		f.problem(where, "output goes with expect: "+f.kind.Found, false)
	}
	return found
}

func (f *testFile) tables(where value.Path, raw any) []TableRows {
	found := []TableRows{}
	if raw == nil {
		return found
	}
	tables, isObject := objectOf(raw)
	if !isObject {
		f.problem(where, "rows is a map from a table's name to a list of its rows", false)
		return found
	}
	for _, pair := range tables {
		table, known := f.known.Get(pair.Key)
		rows, isList := pair.Value.([]any)
		switch {
		case !known:
			f.problem(where.With(pair.Key), "there is no table "+pair.Key+meant(pair.Key, f.known.Names()), true)
		case !isList:
			f.problem(where.With(pair.Key), pair.Key+" holds a list of rows", false)
		default:
			found = append(found, TableRows{pair.Key, f.rows(where.With(pair.Key), table, rows)})
		}
	}
	return found
}

func (f *testFile) rows(where value.Path, table Table, rows []any) []yamltext.Ordered {
	found := []yamltext.Ordered{}
	for index, held := range rows {
		row, isObject := objectOf(held)
		if !isObject {
			f.problem(where.With(index), "a row is a map from a column's name to its value", false)
			continue
		}
		found = append(found, f.row(where.With(index), table, row))
	}
	return found
}

func (f *testFile) row(where value.Path, table Table, row yamltext.Ordered) yamltext.Ordered {
	found := yamltext.Ordered{}
	for _, pair := range row {
		kind, has := table.Type(pair.Key)
		if !has {
			f.problem(where.With(pair.Key), table.Name+" has no column "+pair.Key+meant(pair.Key, table.ColumnNames()), true)
			continue
		}
		typed, err := Typed(kind, pair.Value)
		if err != nil {
			f.problem(where.With(pair.Key), fmt.Sprintf("%s.%s is a %s column: %v", table.Name, pair.Key, kind, err), false)
			continue
		}
		found = append(found, yamltext.Pair{Key: pair.Key, Value: typed})
	}
	return found
}

func (f *testFile) problem(where value.Path, message string, key bool) {
	line, column := 1, 1
	if f.scan.Places != nil {
		line, column = f.scan.Places.At(0, where, key)
	}
	f.problems = append(f.problems, fmt.Sprintf("%s:%d:%d: %s", f.path, line, column, message))
}

// RunTests runs every case of every rule in a scratch database holding the tables known,
// and gives how each went, and each problem with a rule or its tests, in order. Times a
// test gives as offsets are counted back from now. The error is the emulator's when it
// stops answering, since nothing after would run: the results are then those before it.
func RunTests(ctx context.Context, emulator *KustoEmulator, suite []RuleTests, known Tables, now time.Time) ([]CaseResult, error) {
	results := []CaseResult{}
	err := emulator.ScratchDatabase(ctx, func(database string) error {
		run := &testRun{ctx: ctx, emulator: emulator, database: database, known: known, now: now, loaded: map[string]bool{}}
		// A query on no table (print 1) needs none made, and the command that makes them
		// takes at least one.
		if len(known) > 0 {
			if _, err := emulator.Command(ctx, createTables(known), database); err != nil {
				return err
			}
		}
		for _, rule := range suite {
			found, err := run.rule(rule)
			results = append(results, found...)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return results, err
}

// testRun is a run of tests in one scratch database: loaded is the tables the last case
// filled.
type testRun struct {
	ctx      context.Context
	emulator *KustoEmulator
	database string
	known    Tables
	now      time.Time
	loaded   map[string]bool
}

// rule is how each case of rule went, after each problem with it or its tests.
func (r *testRun) rule(rule RuleTests) ([]CaseResult, error) {
	results := []CaseResult{}
	for _, problem := range rule.Problems {
		results = append(results, CaseResult{Rule: rule.Name, Detail: problem})
	}
	if rule.Query == "" || len(rule.Cases) == 0 {
		return results, nil
	}
	refused, err := r.refused(rule, runs(rule, rule.Cases[0]))
	if err != nil {
		return results, err
	}
	if refused != "" {
		return append(results, CaseResult{Rule: rule.Name, Detail: refused}), nil
	}
	required := []string{}
	if rule.Kind.Alerts {
		required = RequiredColumns(rule.Query, r.known.Names())
	}
	for _, found := range rule.Cases {
		result, err := r.runCase(rule, found, required)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}

func createTables(known Tables) string {
	tables := make([]string, len(known))
	for index, table := range known {
		listed := make([]string, len(table.Columns))
		for number, column := range table.Columns {
			listed[number] = "['" + column.Name + "']:" + column.Type
		}
		tables[index] = table.Name + " (" + strings.Join(listed, ", ") + ")"
	}
	return ".create tables " + strings.Join(tables, ", ")
}

// runs is the query a case runs: its own, with its inputs filled, or the rule's.
func runs(rule RuleTests, found Case) string {
	if found.Query != "" {
		return found.Query
	}
	return rule.Query
}

// refused is why the engine will not run a rule's query (its first case's, when cases fill
// inputs), tried on empty tables, or nothing. A mistake in the query fails every case
// alike, so it is said once, where it is in the rule's file, and the cases do not run.
func (r *testRun) refused(rule RuleTests, query string) (string, error) {
	if err := r.clear(); err != nil {
		return "", err
	}
	failure, err := r.failure(query)
	if failure == nil || err != nil {
		return "", err
	}
	if rule.Excluded != "" {
		// Which is at fault, the query or the line added to it? The query alone says.
		written, err := r.failure(rule.Written)
		if err != nil {
			return "", err
		}
		if written == nil {
			return ExplainAppended(sourceOf(rule), rule.Excluded, failure), nil
		}
		failure = written
	}
	filled := ""
	if query != rule.Query {
		filled = query
	}
	return queryFailed(rule, failure, r.known, filled), nil
}

// sourceOf is where a rule's query is in its file, or the file's start when it is not
// known.
func sourceOf(rule RuleTests) QuerySource {
	if rule.Source != nil {
		return *rule.Source
	}
	return QuerySource{Path: rule.Path, Line: 1, Column: 1}
}

// refusal is the engine's refusal in err, or nothing when err is something else: an
// emulator that did not answer, which ends the run.
func refusal(err error) *errs.Error {
	if failure := errs.As(err); failure != nil && failure.Kind == errs.API && failure.Status != 0 {
		return failure
	}
	return nil
}

// failure is the engine's refusal of query, or nothing when it runs.
func (r *testRun) failure(query string) (*errs.Error, error) {
	_, err := r.emulator.Query(r.ctx, query, r.database)
	if refused := refusal(err); refused != nil {
		return refused, nil
	}
	return nil, err
}

// queryFailed is the engine's reason for refusing a rule's query, placed in the rule's
// file: by the query as it is written there, which the line its exclusions append comes
// after, or as a case filled its inputs.
func queryFailed(rule RuleTests, failure *errs.Error, known Tables, filled string) string {
	return ExplainQuery(sourceOf(rule), cmp.Or(filled, rule.Written, rule.Query), failure, known)
}

func (r *testRun) runCase(rule RuleTests, found Case, required []string) (CaseResult, error) {
	result := CaseResult{Rule: rule.Name, Case: found.Name, Expect: found.Expect, Count: found.Count}
	if err := r.load(found); err != nil {
		refused := refusal(err)
		if refused == nil {
			return result, err
		}
		result.Detail = "the rows could not be loaded: " + EngineReason(refused)
		return result, nil
	}
	answer, err := r.emulator.Query(r.ctx, runs(rule, found), r.database)
	if err != nil {
		refused := refusal(err)
		if refused == nil {
			return result, err
		}
		result.Detail = queryFailed(rule, refused, r.known, found.Query)
		return result, nil
	}
	result.Rows, result.Ran = len(answer.Rows), true
	problems := misses(found, required, rule.Mapped, answer.Columns, len(answer.Rows))
	if len(found.Output) > 0 && len(answer.Rows) > 0 {
		problems = append(problems, OutputProblems(found.Output, answer, r.now)...)
	}
	result.Passed, result.Detail = len(problems) == 0, strings.Join(problems, "; ")
	return result, nil
}

// load empties the tables an earlier case filled, then loads this case's rows.
func (r *testRun) load(found Case) error {
	if err := r.clear(); err != nil {
		return err
	}
	for _, table := range found.Rows {
		if len(table.Rows) == 0 {
			continue
		}
		lines := make([]string, len(table.Rows))
		for index, row := range table.Rows {
			lines[index] = jsontext.Dumps(ingested(row, r.now), 0)
		}
		command := ".ingest inline into table " + table.Table + " with (format='multijson') <| " + strings.Join(lines, "\n")
		if _, err := r.emulator.Command(r.ctx, command, r.database); err != nil {
			return err
		}
		r.loaded[table.Table] = true
	}
	return nil
}

// clear empties the tables an earlier case filled.
func (r *testRun) clear() error {
	for _, table := range inOrder(r.loaded) {
		if _, err := r.emulator.Command(r.ctx, ".clear table "+table+" data", r.database); err != nil {
			return err
		}
	}
	clear(r.loaded)
	return nil
}

// ingested is row with each time it gives set, in a run that starts at now.
func ingested(row yamltext.Ordered, now time.Time) yamltext.Ordered {
	set := make(yamltext.Ordered, len(row))
	for index, pair := range row {
		if when, isWhen := pair.Value.(When); isWhen {
			pair.Value = when.At(now)
		}
		set[index] = pair
	}
	return set
}

// Verdict is whether a case passed, given the columns and number of rows its query
// returned, and why not. required are the columns Defender needs; mapped those the rule
// maps; and the case's own Columns those a hunt's result must have.
func Verdict(found Case, required, mapped, columns []string, rows int) (passed bool, detail string) {
	problems := misses(found, required, mapped, columns, rows)
	return len(problems) == 0, strings.Join(problems, "; ")
}

// misses is each thing wrong with the columns and number of rows a case's query returned.
func misses(found Case, required, mapped, columns []string, rows int) []string {
	problems := []string{}
	if expected := unexpected(found, rows); expected != "" {
		problems = append(problems, expected)
	}
	for _, column := range required {
		if !slices.Contains(columns, column) {
			problems = append(problems, "the result has no "+column+", which Defender needs to raise the alert")
		}
	}
	for _, column := range mapped {
		if !slices.Contains(columns, column) && !slices.Contains(required, column) {
			problems = append(problems, "the result has no "+column+", which the rule maps")
		}
	}
	for _, column := range found.Columns {
		if !slices.Contains(columns, column) {
			problems = append(problems, "the result has no "+column+", which the case expects")
		}
	}
	return problems
}

// unexpected is what was wrong with how many rows the query returned, or nothing.
func unexpected(found Case, rows int) string {
	switch {
	case found.Expect == ExpectNoAlert && rows > 0:
		return "it alerted: the query returned " + rowsText(rows)
	case found.Expect == ExpectNoRows && rows > 0:
		return "the query returned " + rowsText(rows) + ", where the test expects none"
	case found.Expect == ExpectNoAlert || found.Expect == ExpectNoRows:
		return ""
	case rows == 0 && found.Expect == ExpectAlert:
		return "no alert: the query returned no rows"
	case rows == 0:
		return "the query returned no rows"
	case found.Count != "" && strconv.Itoa(rows) != found.Count.String():
		return "the query returned " + rowsText(rows) + ", where the test expects " + found.Count.String()
	}
	return ""
}

func rowsText(count int) string {
	if count == 1 {
		return "1 row"
	}
	return strconv.Itoa(count) + " rows"
}
