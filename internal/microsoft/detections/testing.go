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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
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

	timeHint = "write now, an offset back from now such as -10m, -2h or -1h30m, or a time with its " +
		"zone such as 2026-12-01T10:00:00Z"
	// Python's timedelta holds no more days than this, and its datetime no year past 9999.
	mostDays = 999_999_999
)

var (
	// TestSuffixes is how a rule's file, and a test file, may end.
	TestSuffixes = []string{".yaml", ".yml"}
	// CaseKeys is the keys a rule's case may have, and HuntCaseKeys a hunt's.
	CaseKeys     = []string{"name", "description", "expect", "count", "rows"}
	HuntCaseKeys = []string{"name", "description", "expect", "count", "columns", "rows"}
)

// TestKind is what the files under test are: detection rules, whose result must let
// Defender raise an alert, or hunting queries, which only return rows. Each case expects
// Found or Nothing; Alerts says whether Defender's alert columns and the columns a rule
// maps are required of the result, and Columns whether a case may say which columns the
// result must have.
type TestKind struct {
	Noun    string
	Found   string
	Nothing string
	Alerts  bool
	Columns bool
	// NamedBy is why two files of one name cannot both be tested.
	NamedBy string
	// Counted is what a case's count counts.
	Counted string
}

// CaseKeys is the keys a case of this kind may have.
func (k TestKind) CaseKeys() []string {
	if k.Columns {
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

// When is a time a test gives: Back seconds before the run's start, or Fixed when that is
// set.
type When struct {
	Back  int64
	Fixed time.Time
}

// At is this time, in a run that starts at now, as Kusto reads one.
func (w When) At(now time.Time) string {
	moment := w.Fixed
	if moment.IsZero() {
		moment = time.Unix(now.Unix()-w.Back, int64(now.Nanosecond()))
	}
	return moment.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// TableRows is the rows a case gives one table, each a map from a column's name to its
// value, as Typed took it.
type TableRows struct {
	Table string
	Rows  []yamltext.Ordered
}

// Case is one test of a rule: what it should do, and the rows, by table, it runs on. Count
// is how many rows it expects, a whole number of 1 or more in decimal digits, however many
// the file gives it (a message shows it as it is), and empty when the case does not say;
// Columns are those a hunt's result must have.
type Case struct {
	Name    string
	Expect  string
	Count   json.Number
	Rows    []TableRows
	Columns []string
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
	for _, path := range pathTexts(paths) {
		under := []string{path}
		switch {
		case isFolder(path):
			under = yamlFiles(path)
		case !isFile(path):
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
	folder = pathText(folder)
	if !isFolder(folder) {
		return nil, errs.Inputf("there is no tests folder %s", folder).
			WithHint("give the folder holding the rules' tests with --tests")
	}
	found := map[string][]string{}
	for _, path := range yamlFiles(folder) {
		found[stemOf(path)] = append(found[stemOf(path)], path)
	}
	return found, nil
}

// yamlFiles is every YAML file under folder, in order. A link to a file is one, and a link
// to a folder is not followed.
func yamlFiles(folder string) []string {
	found := []string{}
	var walk func(string)
	walk = func(inside string) {
		entries, _ := os.ReadDir(inside)
		for _, entry := range entries {
			path := joined(inside, entry.Name())
			switch {
			case entry.IsDir():
				walk(path)
			case slices.Contains(TestSuffixes, suffixOf(path)) && isFile(path):
				found = append(found, path)
			}
		}
	}
	walk(folder)
	byParts(found)
	return found
}

// joined is name inside folder, with nothing else about either changed.
func joined(folder, name string) string {
	separator := string(filepath.Separator)
	if folder == "." {
		return name
	}
	if strings.HasSuffix(folder, separator) {
		return folder + name
	}
	return folder + separator + name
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
	rulePaths, testsFolder = pathTexts(rulePaths), pathText(testsFolder)
	tests, err := FindTests(testsFolder)
	if err != nil {
		return nil, err
	}
	names := map[string]int{}
	for _, path := range rulePaths {
		names[stemOf(path)]++
	}
	suite := []RuleTests{}
	for _, path := range rulePaths {
		rule := RuleTests{Name: stemOf(path), Path: path, Kind: options.Kind, Mapped: []string{}, Cases: []Case{}, Problems: []string{}}
		if names[rule.Name] > 1 {
			rule.Problems = append(rule.Problems, fmt.Sprintf("%s: another %s file is named %s too, and %s",
				path, rule.Kind.Noun, rule.Name, rule.Kind.NamedBy))
		}
		readRule(&rule, options.Excluded, options.Today)
		if err := readTests(&rule, tests[rule.Name], testsFolder, known); err != nil {
			return nil, err
		}
		if len(options.Cases) > 0 {
			rule.Cases = slices.DeleteFunc(rule.Cases, func(found Case) bool { return !slices.Contains(options.Cases, found.Name) })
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

func readTests(rule *RuleTests, paths []string, folder string, known Tables) error {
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
	if len(f.problems) > before {
		return Case{}, false
	}
	return Case{Name: name.(string), Expect: expect, Count: count, Rows: rows, Columns: columns}, true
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

// misfit is why a value does not fit its column, with how to write it.
type misfit string

func (m misfit) Error() string { return string(m) }

// Typed is value from a test, as a column of the Kusto type kind holds it: an error saying
// how to write it when it does not fit. A time is a When, set when the run starts, and
// null is null in any column.
func Typed(kind string, held any) (any, error) {
	if held == nil {
		return nil, nil
	}
	if fit, known := typedAs[kind]; known {
		return fit(held)
	}
	return held, nil
}

var typedAs = map[string]func(any) (any, error){
	"string":   typedText,
	"int":      typedWhole(32),
	"long":     typedWhole(64),
	"real":     typedReal,
	"decimal":  typedReal,
	"bool":     typedBoolean,
	"datetime": typedTime,
	"guid":     typedGUID,
	"timespan": typedTimespan,
	"dynamic":  func(held any) (any, error) { return held, nil },
}

func typedText(held any) (any, error) {
	switch held.(type) {
	case string:
		return held, nil
	case yamltext.Ordered, map[string]any, []any:
		// Defender holds some JSON in a text column (a Device table's AdditionalFields),
		// which a rule reads with parse_json: the test gives what the column holds.
		return nil, misfit(`write the JSON as text, in quotes: '{"Key": "value"}'`)
	}
	return nil, misfit("put the value in quotes")
}

func typedWhole(bits uint) func(any) (any, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), bits-1)
	lowest := new(big.Int).Neg(limit)
	return func(held any) (any, error) {
		number, isWhole := value.Big(held)
		if !isWhole {
			return nil, misfit(pythonRepr(held) + " is not a whole number")
		}
		if number.Cmp(lowest) < 0 || number.Cmp(limit) >= 0 {
			return nil, misfit(fmt.Sprintf("%s does not fit in %d bits", number, bits))
		}
		return held, nil
	}
}

func typedReal(held any) (any, error) {
	if !value.IsNumber(held) {
		return nil, misfit(pythonRepr(held) + " is not a number")
	}
	if float, isFloat := held.(float64); isFloat && (math.IsInf(float, 0) || math.IsNaN(float)) {
		return nil, misfit("Kusto takes no infinity or nan from JSON: leave the value out")
	}
	return held, nil
}

func typedBoolean(held any) (any, error) {
	if _, isBool := held.(bool); isBool {
		return held, nil
	}
	return nil, misfit(pythonRepr(held) + " is not true or false")
}

func typedTime(held any) (any, error) {
	written, _ := held.(string)
	text := trimSpace(written)
	notTime := misfit(pythonRepr(held) + " is not a time: " + timeHint)
	switch {
	case text == "now":
		return When{}, nil
	case strings.HasPrefix(text, "-"):
		back, isSpan := secondsOf(text[1:])
		if !isSpan {
			return nil, notTime
		}
		return When{Back: back}, nil
	}
	fixed, isTime := isoTime(text)
	if !isTime {
		return nil, notTime
	}
	return When{Fixed: fixed}, nil
}

var unitSeconds = map[rune]int64{'d': 86400, 'h': 3600, 'm': 60, 's': 1}

// secondsOf is how many seconds 90, 90s, 15m, 2h, 1h30m or 7d is, a bare number being
// seconds, and whether text is such a span of more than none. It is util.ParseDuration,
// but for what the Python reads and that does not: a span of more than 292 years, since a
// test may give a time longer ago, and digits of any script; and it takes no sign.
func secondsOf(text string) (int64, bool) {
	written := strings.ReplaceAll(strings.ToLower(trimSpace(text)), " ", "")
	total, number := new(big.Int), new(big.Int)
	digits, units := 0, 0
	for _, char := range written {
		digit, isDigit := digitValue(char)
		size, isUnit := unitSeconds[char]
		switch {
		case isDigit:
			number.Add(number.Mul(number, big.NewInt(10)), big.NewInt(int64(digit)))
			digits++
		case isUnit && digits > 0:
			total.Add(total, number.Mul(number, big.NewInt(size)))
			number, digits = new(big.Int), 0
			units++
		default:
			return 0, false
		}
	}
	switch {
	case digits > 0 && units > 0:
		return 0, false
	case digits > 0:
		total = number
	}
	if total.Sign() < 1 || total.Cmp(big.NewInt(mostDays*86400)) > 0 {
		return 0, false
	}
	return total.Int64(), true
}

// digitValue is what a digit of any script counts for (Unicode's decimal digits, which
// stand in runs of ten from each script's zero), and whether char is one.
func digitValue(char rune) (int, bool) {
	for _, run := range unicode.Nd.R16 {
		if char >= rune(run.Lo) && char <= rune(run.Hi) {
			return int(char-rune(run.Lo)) % 10, true
		}
	}
	for _, run := range unicode.Nd.R32 {
		if char >= rune(run.Lo) && char <= rune(run.Hi) {
			return int(char-rune(run.Lo)) % 10, true
		}
	}
	return 0, false
}

func typedGUID(held any) (any, error) {
	if text, isString := held.(string); isString && isGUID(text) {
		return held, nil
	}
	return nil, misfit(pythonRepr(held) + " is not a GUID")
}

// isGUID reports whether text is 8, 4, 4, 4 and 12 hexadecimal digits, dashes between.
func isGUID(text string) bool {
	if len(text) != 36 {
		return false
	}
	for index, char := range []byte(text) {
		dash := index == 8 || index == 13 || index == 18 || index == 23
		if dash != (char == '-') || !dash && !isHex(rune(char)) {
			return false
		}
	}
	return true
}

func typedTimespan(held any) (any, error) {
	if text, isString := held.(string); isString && isTimespan(text) {
		return held, nil
	}
	return nil, misfit(pythonRepr(held) + " is not a timespan: write hh:mm:ss or d.hh:mm:ss")
}

// isTimespan reports whether text is a timespan as Kusto writes one: hh:mm:ss, with days
// and a dot before it, a fraction of a second after it and a minus first, each or none.
func isTimespan(text string) bool {
	chars := []rune(strings.TrimPrefix(text, "-"))
	digitsAt := func(index int) int { return runEnd(chars, index, pythonDigit) - index }
	index := 0
	// The days, when the digits that start it are followed by a dot.
	if days := digitsAt(0); days > 0 && days < len(chars) && chars[days] == '.' {
		index = days + 1
	}
	hours := min(digitsAt(index), 2)
	if hours == 0 {
		return false
	}
	index += hours
	for range 2 {
		if index >= len(chars) || chars[index] != ':' || digitsAt(index+1) < 2 {
			return false
		}
		index += 3
	}
	if index < len(chars) && chars[index] == '.' {
		fraction := min(digitsAt(index+1), 7)
		if fraction == 0 {
			return false
		}
		index += 1 + fraction
	}
	return index == len(chars)
}

// RunTests runs every case of every rule in a scratch database holding the tables known,
// and gives how each went, and each problem with a rule or its tests, in order. Times a
// test gives as offsets are counted back from now. The error is the emulator's when it
// stops answering, since nothing after would run: the results are then those before it.
func RunTests(ctx context.Context, emulator *KustoEmulator, suite []RuleTests, known Tables, now time.Time) ([]CaseResult, error) {
	results := []CaseResult{}
	err := emulator.ScratchDatabase(ctx, func(database string) error {
		run := &testRun{ctx: ctx, emulator: emulator, database: database, known: known, now: now, loaded: map[string]bool{}}
		if _, err := emulator.Command(ctx, createTables(known), database); err != nil {
			return err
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
	refused, err := r.refused(rule)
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

// refused is why the engine will not run a rule's query, tried on empty tables, or
// nothing. A mistake in the query fails every case alike, so it is said once, where it is
// in the rule's file, and the cases do not run.
func (r *testRun) refused(rule RuleTests) (string, error) {
	if err := r.clear(); err != nil {
		return "", err
	}
	failure, err := r.failure(rule.Query)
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
	return queryFailed(rule, failure, r.known), nil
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
// after.
func queryFailed(rule RuleTests, failure *errs.Error, known Tables) string {
	written := rule.Written
	if written == "" {
		written = rule.Query
	}
	return ExplainQuery(sourceOf(rule), written, failure, known)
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
	answer, err := r.emulator.Query(r.ctx, rule.Query, r.database)
	if err != nil {
		refused := refusal(err)
		if refused == nil {
			return result, err
		}
		result.Detail = queryFailed(rule, refused, r.known)
		return result, nil
	}
	result.Rows, result.Ran = len(answer.Rows), true
	result.Passed, result.Detail = Verdict(found, required, rule.Mapped, answer.Columns, len(answer.Rows))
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
	return len(problems) == 0, strings.Join(problems, "; ")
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
