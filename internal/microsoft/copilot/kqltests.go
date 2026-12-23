package copilot

// Test Copilot agents' KQL offline, in the Kusto emulator: .kql files, and the Template of
// each KQL skill in a Security Copilot manifest.
//
// A query's tests are the file <name>.yaml anywhere under the tests folder, named for the
// .kql file's stem or the skill's Name, in the format of xdr hunts test with two keys more:
//
//	cases:
//	  - name: Two high severity incidents breach the four hour SLA
//	    inputs: {SlaHours: "4"}        # values for the query's {{Name}} placeholders
//	    expect: rows                   # or no_rows
//	    count: 2                       # optional: exactly this many rows
//	    columns: [IncidentId, AgeHours]
//	    output:                        # optional: rows the result must hold
//	      - {IncidentId: "1", AgeHours: 6}
//	    rows:
//	      SecurityIncident:
//	        - {IncidentName: "1", Severity: High, CreatedTime: -6h}
//
// Each case fills the placeholders with its inputs, and a skill's DefaultValue fills one a
// case leaves out. A placeholder that is not an input's name ({{dataset:X}}) is the source
// of a query not yet rendered, and is said, not run.
//
// The tables a query runs on are those of the product it targets: a skill's Target
// (Defender, or Sentinel and Log Analytics, or none for Kusto), and for a .kql file the
// target given, or else its name (alerts.sentinel.kql), or else Sentinel's when it names a
// table only a workspace has, and Defender's otherwise. Sentinel's are a Log Analytics
// workspace's, with Defender XDR's tables as its connector writes them there, as Azure
// Monitor's reference lists them (TimeGenerated, no Timestamp). Defender's are its advanced
// hunting tables, with a workspace's own (SigninLogs) beside them, as advanced hunting shows
// them once a Sentinel workspace is onboarded to the Defender portal. Tables of one's own
// (--tables) come on top.
//
// So:
//
//	queries, err := FindQueries([]string{"build/test/agent"}, AutoTables)
//	groups, err := LoadQueryTests(queries, "tests", extra, nil)
//	for _, group := range groups {
//		results, err := detections.RunTests(ctx, emulator, group.Suite, group.Known, now)
//	}

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

// The tables a query runs on: AutoTables, for a .kql file, decides by its name and the
// tables it names.
const (
	AutoTables     = "auto"
	DefenderTables = "defender"
	SentinelTables = "sentinel"
	NoTables       = "none"
)

// TableTargets is every one of them.
var TableTargets = []string{AutoTables, DefenderTables, SentinelTables, NoTables}

// QueryTests is the tests of an agent's queries.
var QueryTests = detections.TestKind{
	Noun: "query", Plural: "queries", Found: detections.ExpectRows, Nothing: detections.ExpectNoRows, Columns: true, Inputs: true,
	NamedBy: "a query's tests are found by its name",
	Counted: "how many rows the query returns",
}

// skillTables is the tables each KQL skill's Target runs on: Defender's for any other.
var skillTables = map[string]string{
	"Sentinel": SentinelTables, "SentinelDataLake": SentinelTables, "LogAnalytics": SentinelTables, "Kusto": NoTables,
}

const kqlSuffix = ".kql"

// Query is a query to test: its Name (which names its tests), the file it is in, the query
// as written there and where, the tables it runs on (DefenderTables, SentinelTables or
// NoTables), its inputs' default values, and what stops it being tested.
type Query struct {
	Name     string
	Path     string
	Text     string
	Source   *detections.QuerySource
	Tables   string
	Defaults map[string]string
	Problems []string
}

// FindQueries is the queries paths name: each .kql file and each KQL skill of a Security
// Copilot manifest, given or in a folder (at any depth). target says which product's tables
// a .kql file runs on.
func FindQueries(paths []string, target string) ([]Query, error) {
	if !slices.Contains(TableTargets, target) {
		return nil, fmt.Errorf("target is one of %s", strings.Join(TableTargets, ", "))
	}
	found := []Query{}
	for _, path := range pathlib.Texts(paths) {
		files, err := queryFiles(path)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			inside, err := queriesIn(file, target)
			if err != nil {
				return nil, err
			}
			found = append(found, inside...)
		}
	}
	return found, nil
}

func queriesIn(file, target string) ([]Query, error) {
	if pathlib.Suffix(file) != kqlSuffix {
		return skillQueries(file)
	}
	query, err := kqlFile(file, target)
	return []Query{query}, err
}

// queryFiles is path, when it is a file, or the .kql files and the Security Copilot
// manifests under it, but hidden ones.
func queryFiles(path string) ([]string, error) {
	if pathlib.IsFile(path) {
		return []string{path}, nil
	}
	if !pathlib.IsFolder(path) {
		return nil, errs.Inputf("%s does not exist", path).WithHint("name .kql files, manifests or folders")
	}
	found := []string{}
	for _, file := range pathlib.Under(path) {
		suffix := pathlib.Suffix(file)
		if dotted(path, file) || !pathlib.IsFile(file) {
			continue
		}
		if suffix == kqlSuffix || slices.Contains(dataSuffixes, suffix) && dataKind(file) == securityCopilotManifest {
			found = append(found, file)
		}
	}
	pathlib.Sort(found)
	return found, nil
}

// dotted reports whether a file under folder is hidden, or in a hidden folder there.
func dotted(folder, file string) bool {
	for path := file; path != folder && path != pathlib.Parent(path); path = pathlib.Parent(path) {
		if strings.HasPrefix(pathlib.Name(path), ".") {
			return true
		}
	}
	return false
}

func kqlFile(path, target string) (Query, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return Query{}, err
	}
	query := Query{Name: pathlib.Stem(path), Path: path, Text: file.Text, Tables: target,
		Source: &detections.QuerySource{Path: path, Line: 1, Column: 1, Block: &detections.QueryBlock{}}}
	if util.PythonStrip(file.Text) == "" {
		query.Problems = append(query.Problems, path+": the file holds no query")
	}
	if target == AutoTables {
		query.Tables = tablesFor(query.Name, file.Text)
	}
	return query, nil
}

// tablesFor is the tables a .kql file runs on, by its name's last part (.defender,
// .sentinel), else Sentinel's for a query that names a table only a workspace has and none
// only Defender has, else Defender's.
func tablesFor(stem, text string) string {
	if dot := strings.LastIndexByte(stem, '.'); dot >= 0 {
		if named := strings.ToLower(stem[dot+1:]); named == DefenderTables || named == SentinelTables {
			return named
		}
	}
	defender, sentinel := detections.DefenderTables(), detections.SentinelTables()
	onlySentinel := false
	for _, name := range detections.Referenced(text, append(defender.Names(), sentinel.Names()...)) {
		if !sentinel.Has(name) {
			return DefenderTables
		}
		onlySentinel = onlySentinel || !defender.Has(name)
	}
	if onlySentinel {
		return SentinelTables
	}
	return DefenderTables
}

// skillQueries is each KQL skill of the Security Copilot manifest at path.
func skillQueries(path string) ([]Query, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return nil, err
	}
	scanned := yamlreader.Scan(file.Text)
	if scanned.Err != nil || scanned.Places == nil {
		return nil, errs.Inputf("%s cannot be read: %v", path, scanned.Err)
	}
	if kindOf(scanned.Documents[0]) != securityCopilotManifest {
		return nil, errs.Inputf("%s is not a Security Copilot manifest", path).
			WithHint("name .kql files, or manifests with a Descriptor")
	}
	found := []Query{}
	for number, group := range objectsAt(objectOf(scanned.Documents[0]), "SkillGroups") {
		if format, _ := textAt(group, "Format"); strings.ToLower(format) != "kql" {
			continue
		}
		for index, skill := range objectsAt(group, "Skills") {
			found = append(found, skillQuery(path, file.Text, scanned.Places, value.Path{"SkillGroups", number, "Skills", index}, skill))
		}
	}
	return found, nil
}

func skillQuery(path, text string, places *yamlreader.Places, where value.Path, skill value.Object) Query {
	settings := objectAt(skill, "Settings")
	query := Query{Name: "skill " + pytext.Repr([]any(where)), Path: path, Tables: DefenderTables, Defaults: defaultsOf(skill)}
	if name := at(skill, "Name"); name != nil && name != "" {
		query.Name = written(name)
	}
	if named, _ := textAt(settings, "Target"); skillTables[named] != "" {
		query.Tables = skillTables[named]
	}
	template := at(settings, "Template")
	if !filled(template) {
		line, column := places.At(0, where.With("Settings"), false)
		query.Problems = append(query.Problems, fmt.Sprintf("%s:%d:%d: %s has no Template to test (a TemplateUrl or TemplateFile "+
			"is read when the skill runs)", path, line, column, query.Name))
		return query
	}
	query.Text = template.(string)
	line, column := places.At(0, where.With("Settings").With("Template"), false)
	source := detections.SourceOf(path, text, line, column, query.Text)
	query.Source = &source
	return query
}

// defaultsOf is a skill's inputs' default values, as text.
func defaultsOf(skill value.Object) map[string]string {
	found := map[string]string{}
	for _, input := range objectsAt(skill, "Inputs") {
		name, isText := textAt(input, "Name")
		if held, canFill := detections.InputText(at(input, "DefaultValue")); isText && canFill {
			found[name] = held
		}
	}
	return found
}

// QueryGroup is queries with their tests, and the tables they all run on.
type QueryGroup struct {
	Known detections.Tables
	Suite []detections.RuleTests
}

// LoadQueryTests is each query with its tests from testsFolder, read and checked against
// the tables it runs on, with extra on top; given cases, only the cases of those names. The
// queries come in groups, each with the tables its queries run on, in the order the first
// of each was given. The error is an Input error when there is no tests folder, or a test
// file cannot be read.
func LoadQueryTests(queries []Query, testsFolder string, extra detections.Tables, cases []string) ([]QueryGroup, error) {
	testsFolder = pathlib.Text(testsFolder)
	tests, err := detections.FindTests(testsFolder)
	if err != nil {
		return nil, err
	}
	names := map[string]int{}
	for _, query := range queries {
		names[query.Name]++
	}
	groups, at := []QueryGroup{}, map[string]int{}
	for _, query := range queries {
		number, begun := at[query.Tables]
		if !begun {
			number = len(groups)
			at[query.Tables] = number
			groups = append(groups, QueryGroup{Known: KnownTables(query.Tables, extra)})
		}
		group := &groups[number]
		rule := query.tests(names[query.Name] > 1)
		if err := detections.ReadTests(&rule, tests[query.Name], testsFolder, group.Known, cases); err != nil {
			return nil, err
		}
		query.fillInputs(&rule)
		group.Suite = append(group.Suite, rule)
	}
	return groups, nil
}

// KnownTables is the tables a query runs on, and then extra: a workspace's for
// SentinelTables; for DefenderTables, Defender's, with a workspace's own beside them; none
// for NoTables.
func KnownTables(which string, extra detections.Tables) detections.Tables {
	switch which {
	case SentinelTables:
		return detections.SentinelTables().With(extra)
	case DefenderTables:
		return detections.SentinelTables().With(detections.DefenderTables()).With(extra)
	}
	return detections.Tables{}.With(extra)
}

// tests is the query to test, with what stops it being tested: it does not run when
// anything does.
func (q Query) tests(repeated bool) detections.RuleTests {
	rule := detections.RuleTests{Name: q.Name, Path: q.Path, Kind: QueryTests, Source: q.Source, Query: q.Text, Written: q.Text,
		Mapped: []string{}, Cases: []detections.Case{}, Problems: slices.Clone(q.Problems)}
	if repeated {
		rule.Problems = append(rule.Problems, fmt.Sprintf("%s: another query is named %s too, and %s", q.Path, q.Name, QueryTests.NamedBy))
	}
	for _, name := range placeholders(q.Text) {
		if !inputName.MatchString(name) {
			rule.Problems = append(rule.Problems, fmt.Sprintf("%s: {{%s}} is not an input: render the query in test mode first",
				q.place(name), name))
		}
	}
	if len(rule.Problems) > 0 {
		rule.Query = ""
	}
	return rule
}

// place is where a placeholder is first written in the query's file, as file:line:column.
func (q Query) place(name string) string {
	source := detections.QuerySource{Path: q.Path, Line: 1, Column: 1}
	if q.Source != nil {
		source = *q.Source
	}
	before := q.Text[:max(strings.Index(q.Text, "{{"+name), 0)]
	line := strings.Count(before, "\n") + 1
	position := utf8.RuneCountInString(before[strings.LastIndexByte(before, '\n')+1:]) + 1
	fileLine, column, placed := source.Place(q.Text, line, position)
	if !placed {
		fileLine, column = source.Line, source.Column
	}
	return fmt.Sprintf("%s:%d:%d", q.Path, fileLine, column)
}

// fillInputs fills each case's query with its inputs (or the skill's defaults), and notes a
// case that leaves a placeholder empty, or gives an input the query does not have.
func (q Query) fillInputs(rule *detections.RuleTests) {
	if rule.Query == "" {
		return
	}
	wanted := placeholders(q.Text)
	usable := []detections.Case{}
	for _, found := range rule.Cases {
		problems := q.inputProblems(found, wanted)
		for _, problem := range problems {
			rule.Problems = append(rule.Problems, fmt.Sprintf("%s: case %s: %s", rule.Tests, util.PythonRepr(found.Name), problem))
		}
		if len(problems) > 0 {
			continue
		}
		if len(wanted) > 0 {
			found.Query = fill(q.Text, q.values(found))
		}
		usable = append(usable, found)
	}
	rule.Cases = usable
}

// values is what fills the query for a case: its inputs, and a default for one it leaves
// out.
func (q Query) values(found detections.Case) map[string]string {
	values := map[string]string{}
	for name, held := range q.Defaults {
		values[name] = held
	}
	for _, input := range found.Inputs {
		values[input.Key], _ = input.Value.(string)
	}
	return values
}

func (q Query) inputProblems(found detections.Case, wanted []string) []string {
	problems := []string{}
	for _, name := range wanted {
		if _, isDefault := q.Defaults[name]; !isDefault && !found.Inputs.Has(name) {
			problems = append(problems, fmt.Sprintf("gives no value for {{%s}}: add it to the case's inputs", name))
		}
	}
	for _, name := range found.Inputs.Keys() {
		if slices.Contains(wanted, name) {
			continue
		}
		problem := fmt.Sprintf("the query has no {{%s}}", name)
		if guess, near := util.Closest(name, wanted); near {
			problem += "; did you mean " + guess + "?"
		}
		problems = append(problems, problem)
	}
	return problems
}

// fill is text with each {{Name}} placeholder values gives replaced by its value.
func fill(text string, values map[string]string) string {
	return placeholderForm.ReplaceAllStringFunc(text, func(placeholder string) string {
		name := util.PythonStrip(placeholder[2 : len(placeholder)-2])
		if held, given := values[name]; given {
			return held
		}
		return placeholder
	})
}
