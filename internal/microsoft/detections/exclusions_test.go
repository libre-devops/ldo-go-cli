package detections

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

var exclusionsToday = time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)

func loadedExclusions(t *testing.T, text string) LoadedExclusions {
	t.Helper()
	return ReadExclusions([]string{written(t, "exclusions.yaml", text)})
}

// placedRows is notes as rows of line, column, severity and message.
func placedRows(found []FileNote) [][]any {
	rows := [][]any{}
	for _, placed := range found {
		rows = append(rows, []any{placed.Note.Line, placed.Note.Column, placed.Note.Severity, placed.Note.Message})
	}
	return rows
}

func day(t *testing.T, text string) time.Time {
	t.Helper()
	found, isDate := dateOf(text)
	if !isDate {
		t.Fatalf("%s is no date", text)
	}
	return found
}

// Every case in the shared detection-exclusions.json, which the Python ldo and the
// Terraform module meet too, appending the same line at deploy.
func TestSharedExclusionCases(t *testing.T) {
	for _, shared := range sharedcases.Cases(t, "detection-exclusions") {
		t.Run(sharedcases.Name(shared), func(t *testing.T) {
			entries, _ := shared.Get("exclusions")
			read := loadedExclusions(t, jsontext.Dumps(yamltext.Ordered{{Key: "exclusions", Value: entries}}, 0))
			if len(read.Notes) != 0 {
				t.Fatalf("notes %v", read.Notes)
			}
			today := day(t, sharedcases.Text(shared, "today"))
			held, _ := shared.Get("rules")
			deployed, rules := yamltext.Ordered{}, []RuleFile{}
			for _, item := range held.([]any) {
				file := sharedcases.Text(item.(yamltext.Ordered), "file")
				spec := mapping(valueOf(item.(yamltext.Ordered), "rule"))
				names := RuleNames(file, spec)
				line := ExclusionsWhere(names, EntityColumns(spec), read.Exclusions, today)
				deployed = deployed.Set(names[0], ApplyExclusions(sharedcases.Text(spec, "query"), line))
				rules = append(rules, RuleFile{file, spec})
			}
			wanted, _ := shared.Get("queries")
			if got, want := sharedcases.Shape(sortedObject(deployed)), sharedcases.Shape(sortedObject(wanted.(yamltext.Ordered))); got != want {
				t.Errorf("queries:\n got %s\nwant %s", got, want)
			}
			// Every case is one check finds nothing wrong with, but an exclusion's date.
			for _, found := range CheckExclusions(read, rules, today) {
				if !strings.Contains(found.Note.Message, "expire") {
					t.Errorf("note %+v", found)
				}
			}
		})
	}
}

// sortedObject is object with its keys in order, since the Python compares two maps.
func sortedObject(object yamltext.Ordered) yamltext.Ordered {
	inOrder := slices.Clone(object)
	slices.SortFunc(inOrder, func(first, second yamltext.Pair) int { return strings.Compare(first.Key, second.Key) })
	return inOrder
}

func TestTheKindsAreTheSharedFiles(t *testing.T) {
	wanted, _ := sharedcases.File(t, "detection-exclusions").Get("kinds")
	kinds := make([]any, len(ExclusionKinds))
	for index, kind := range ExclusionKinds {
		kinds[index] = kind
	}
	if got, want := sharedcases.Shape(kinds), sharedcases.Shape(wanted); got != want {
		t.Errorf("kinds:\n got %s\nwant %s", got, want)
	}
}

const exclusionEntry = `exclusions:
  - kind: accounts
    values: [svc-backup@contoso.com]
    rules: [group-added]
    reason: The backup service.
    expires: 2027-06-30
`

func TestAnEntryIsReadWithWhereEachPartWasWritten(t *testing.T) {
	path := written(t, "exclusions.yaml", exclusionEntry+"    ticket: CHG1\n    columns: [AccountUpn]\n")
	read := ReadExclusions([]string{path})
	if len(read.Exclusions) != 1 || read.Files != 1 || len(read.Notes) != 0 || len(read.Errors()) != 0 {
		t.Fatalf("read %+v", read)
	}
	exclusion := read.Exclusions[0]
	want := Exclusion{
		Kind: "accounts", Values: []string{"svc-backup@contoso.com"}, Rules: []string{"group-added"}, Reason: "The backup service.",
		Expires: time.Date(2027, 6, 30, 0, 0, 0, 0, time.UTC), Ticket: "CHG1", Columns: []string{"AccountUpn"}, Path: path,
		Places: exclusion.Places,
	}
	if !reflect.DeepEqual(exclusion, want) {
		t.Errorf("exclusion %+v", exclusion)
	}
	for part, want := range map[string][2]int{"expires": {6, 14}, "rules.0": {4, 13}, "nowhere": {2, 5}, "": {2, 5}, "values.0": {3, 14}, "kind": {2, 11}} {
		if line, column := exclusion.At(part); line != want[0] || column != want[1] {
			t.Errorf("%s is at %d:%d, want %v", part, line, column, want)
		}
	}
	if line, column := (Exclusion{}).At("kind"); line != 1 || column != 1 {
		t.Errorf("at %d:%d", line, column)
	}
}

const brokenExclusions = `exclusions:
  - kind: acounts
    values: [x, 12, "two\nlines", ""]
    rules: ["*", group-added]
    reason: ""
    expires: 2026-02-30
    owner: me
    columns: [Bad Name]
  - kind: hosts
  - just a value
  - kind: urls
    values: []
    rules: [a]
    reason: [not, text]
    expires: 20270101
version: 2
`

func TestEachProblemInAnEntryIsPlacedAndTheEntryLeftOut(t *testing.T) {
	read := loadedExclusions(t, brokenExclusions)
	shape := "write exclusions: followed by a list of entries, each with kind, values, rules, reason, expires"
	want := [][]any{
		{16, 1, "error", "unknown key version: " + shape},
		{2, 11, "error", "acounts is not an entity mapping group: did you mean accounts?"},
		{3, 17, "error", "each of values is text, and not empty: quote a number"},
		{3, 21, "error", "each of values is one line"},
		{3, 35, "error", "each of values is text, and not empty: quote a number"},
		{4, 12, "error", `"*" means every rule: write it alone`},
		{5, 13, "error", "reason is text, and not empty"},
		{6, 14, "error", "expires is a date, such as 2027-03-31, not '2026-02-30'"},
		{7, 5, "error", "unknown key owner: an exclusion has kind, values, rules, reason, expires, ticket, columns"},
		{8, 15, "error", "Bad Name is not a column name"},
		{9, 5, "error", "the exclusion has no values"},
		{9, 5, "error", "the exclusion has no rules"},
		{9, 5, "error", "the exclusion has no reason"},
		{9, 5, "error", "the exclusion has no expires"},
		{10, 5, "error", "an exclusion is a mapping: " + shape},
		{12, 13, "error", "values is a list, and not empty"},
		{14, 13, "error", "reason is text, and not empty"},
		{15, 14, "error", "expires is a date, such as 2027-03-31, not 20270101"},
	}
	if rows := placedRows(read.Notes); len(read.Exclusions) != 0 || !reflect.DeepEqual(rows, want) {
		t.Errorf("exclusions %v, notes:\n%v", read.Exclusions, rows)
	}
	if !reflect.DeepEqual(read.Errors(), read.Notes) {
		t.Errorf("errors %v", read.Errors())
	}
	for _, found := range read.Notes {
		if found.Note.Rule != ExclusionRule {
			t.Errorf("rule %s", found.Note.Rule)
		}
	}
}

func TestAnEntryWithNoKindSaysSo(t *testing.T) {
	read := loadedExclusions(t, strings.Replace(exclusionEntry, "  - kind: accounts\n    values", "  - values", 1))
	if rows := placedRows(read.Notes); !reflect.DeepEqual(rows, [][]any{{2, 5, "error", "the exclusion has no kind"}}) {
		t.Errorf("notes %v", rows)
	}
}

func TestAKindOrDateLeftEmptySaysSo(t *testing.T) {
	text := strings.Replace(strings.Replace(exclusionEntry, "kind: accounts", "kind:", 1), "expires: 2027-06-30", "expires:", 1)
	rows := placedRows(loadedExclusions(t, text).Notes)
	if len(rows) != 2 || !strings.HasPrefix(rows[0][3].(string), "kind is an entity mapping group, one of accounts, amazon_resources") ||
		rows[1][3] != "expires is a date, such as 2027-03-31, not None" {
		t.Errorf("notes %v", rows)
	}
}

func TestADateIsOneTheCalendarHas(t *testing.T) {
	for text, isDate := range map[string]bool{
		"2027-03-31": true, "2024-02-29": true, "0001-01-01": true, "9999-12-31": true, "2027-02-29": false, "0000-01-01": false,
		"2027-3-31": false, "2027-13-01": false, "2027-03-31 ": false, "2027/03/31": false, "20270331": false, "2027-03-3x": false, "": false,
	} {
		if _, found := dateOf(text); found != isDate {
			t.Errorf("%q: %v", text, found)
		}
	}
	for text, want := range map[string]string{"expires: [2027]": "[2027]", "expires: 1.5": "1.5", "expires: true": "True", "expires: {a: b}": "{'a': 'b'}"} {
		rows := placedRows(loadedExclusions(t, strings.Replace(exclusionEntry, "expires: 2027-06-30", text, 1)).Notes)
		if len(rows) != 1 || rows[0][3] != "expires is a date, such as 2027-03-31, not "+want {
			t.Errorf("%s: %v", text, rows)
		}
	}
}

func TestABadColumnIsPlacedAtItsOwnItemPastOneLeftOut(t *testing.T) {
	rows := placedRows(loadedExclusions(t, exclusionEntry+"    columns: [1, Bad Name]\n").Notes)
	if len(rows) != 2 || rows[0][3] != "each of columns is text, and not empty: quote a number" || rows[1][3] != "Bad Name is not a column name" ||
		rows[1][1] != rows[0][1].(int)+3 {
		t.Errorf("notes %v", rows)
	}
	for text, isName := range map[string]bool{"A": true, "_a9": true, "9a": false, "a b": false, "": false, "caf\u00e9": false, "a-b": false} {
		if found := isColumnName(text); found != isName {
			t.Errorf("%q: %v", text, found)
		}
	}
}

func TestAKindWithNoNearNameListsThemAll(t *testing.T) {
	rows := placedRows(loadedExclusions(t, strings.Replace(exclusionEntry, "kind: accounts", "kind: zzzzzz", 1)).Notes)
	if len(rows) != 1 || !strings.HasPrefix(rows[0][3].(string), "zzzzzz is not an entity mapping group (one of accounts, ") {
		t.Errorf("notes %v", rows)
	}
}

func TestAFileThatIsNotOneOfExclusionsIsOneProblem(t *testing.T) {
	for name, tc := range map[string]struct{ text, message string }{
		"not-yaml":   {"a: [", "not YAML"},
		"a-list":     {"[1, 2]", "no exclusions: write exclusions: followed by a list"},
		"not-a-list": {"exclusions: {}", "no exclusions:"},
		"empty":      {"", "the input is empty"},
		"tab":        {"exclusions:\n\t- a\n", ")"},
	} {
		t.Run(name, func(t *testing.T) {
			rows := placedRows(loadedExclusions(t, tc.text).Notes)
			if len(rows) != 1 || !strings.Contains(rows[0][3].(string), tc.message) {
				t.Errorf("notes %v", rows)
			}
		})
	}
}

func TestAWordTerraformReadsAsTrueOrFalseIsToBeQuoted(t *testing.T) {
	// The module is given true or false by yamldecode, and refuses it.
	for name, tc := range map[string]struct {
		written string
		notes   [][]any
	}{
		"flow": {"values: [yes, 'yes', \"on\", Off]", [][]any{
			{3, 14, "error", "yes is true to Terraform's yamldecode, not text: quote it"},
			{3, 32, "error", "Off is false to Terraform's yamldecode, not text: quote it"},
		}},
		"block": {"values:\n      - n\n      - nobody@contoso.com", [][]any{
			{4, 9, "error", "n is false to Terraform's yamldecode, not text: quote it"},
		}},
		"columns": {"values: [svc-backup@contoso.com]\n    columns: [ON]", [][]any{
			{4, 15, "error", "ON is true to Terraform's yamldecode, not text: quote it"},
		}},
		"text-to-both": {"values: [yEs, 'no', True-ish]", [][]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			read := loadedExclusions(t, strings.Replace(exclusionEntry, "values: [svc-backup@contoso.com]", tc.written, 1))
			if rows := placedRows(read.Notes); !reflect.DeepEqual(rows, tc.notes) || (len(read.Exclusions) == 1) != (len(tc.notes) == 0) {
				t.Errorf("notes %v, exclusions %v", rows, read.Exclusions)
			}
		})
	}
}

func TestASecondDocumentIsRefusedAsTerraformRefusesTheFile(t *testing.T) {
	read := loadedExclusions(t, exclusionEntry+"---\n"+exclusionEntry)
	want := [][]any{{8, 1, "error", "an exclusions file holds one document, and Terraform refuses a second: move its " +
		"entries into the list above, or a file of their own"}}
	if rows := placedRows(read.Notes); len(read.Exclusions) != 0 || !reflect.DeepEqual(rows, want) {
		t.Errorf("notes %v", rows)
	}
}

func TestAnExclusionsFileThatCannotBeReadIsOneProblem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binary.yaml")
	if err := os.WriteFile(path, []byte("\xff\xfe\x00bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := ReadExclusions([]string{path, filepath.Join(t.TempDir(), "none.yaml")})
	if rows := placedRows(read.Notes); len(rows) != 2 || !reflect.DeepEqual(rows[0][:3], []any{1, 1, "error"}) || read.Files != 2 {
		t.Errorf("notes %v", rows)
	}
}

func TestAnExclusionsYAMLErrorWithoutAPlaceIsPlacedAtTheStart(t *testing.T) {
	want := jsontext.Note{Line: 1, Column: 1, Severity: "error", Rule: ExclusionRule, Message: "the input is empty"}
	if note := notReadNote(ExclusionRule, nil); note != want {
		t.Errorf("note %+v", note)
	}
}

func TestARuleIsNamedByItsIDAndItsFileName(t *testing.T) {
	for name, tc := range map[string]struct {
		spec  string
		names []string
	}{
		"none":    {"{}", []string{"group-added"}},
		"text":    {"{id: custom-id}", []string{"custom-id", "group-added"}},
		"number":  {"{id: 4021}", []string{"4021", "group-added"}},
		"same":    {"{id: group-added}", []string{"group-added"}},
		"boolean": {"{id: true}", []string{"group-added"}},
		"blank":   {"{id: '  '}", []string{"group-added"}},
		"float":   {"{id: 1.5}", []string{"group-added"}},
		"hex":     {"{id: 0x10}", []string{"16", "group-added"}},
		"list":    {"{id: [a]}", []string{"group-added"}},
	} {
		t.Run(name, func(t *testing.T) {
			if names := RuleNames(filepath.Join("identity", "group-added.yaml"), specOf(t, tc.spec)); !reflect.DeepEqual(names, tc.names) {
				t.Errorf("names %v", names)
			}
		})
	}
}

func TestEntityColumnsAreReadByKindOnceEachInOrder(t *testing.T) {
	spec := specOf(t, `
alert:
  entity_mappings:
    accounts: [{upn_column: B, name_column: A}, {upn_column: B}]
    hosts: not a list
    ips: [{address_column: ""}, {address_column: 7}, {scope: x}, text]
`)
	if found := EntityColumns(spec); !reflect.DeepEqual(found, map[string][]string{"accounts": {"B", "A"}}) {
		t.Errorf("columns %v", found)
	}
	if found := EntityColumns(nil); len(found) != 0 {
		t.Errorf("columns %v", found)
	}
}

func checkedRules(t *testing.T) []RuleFile {
	t.Helper()
	return []RuleFile{
		{filepath.Join("rules", "identity", "group-added.yaml"), specOf(t,
			"alert: {entity_mappings: {accounts: [{upn_column: TargetAccountUpn}, {name_column: AccountName}]}}")},
		{filepath.Join("rules", "network", "rdp.yaml"), specOf(t,
			"{id: remote-desktop, alert: {entity_mappings: {hosts: [{name_column: DeviceName}]}}}")},
	}
}

func checkedOn(t *testing.T, text string, today time.Time) [][]any {
	t.Helper()
	read := loadedExclusions(t, text)
	if len(read.Notes) != 0 {
		t.Fatalf("notes %v", read.Notes)
	}
	return placedRows(CheckExclusions(read, checkedRules(t), today))
}

func checked(t *testing.T, text string) [][]any {
	t.Helper()
	return checkedOn(t, text, exclusionsToday)
}

func TestAnExclusionThatAppliesIsFine(t *testing.T) {
	if rows := checked(t, exclusionEntry); len(rows) != 0 {
		t.Errorf("notes %v", rows)
	}
	// The day is the one today is in, whatever the time of it.
	if rows := checkedOn(t, exclusionEntry, time.Date(2027, 6, 30, 23, 59, 0, 0, time.UTC)); len(rows) != 1 ||
		rows[0][3] != "expires today, on 2027-06-30: renew it, or let it lapse" {
		t.Errorf("notes %v", rows)
	}
}

func TestAnExclusionNearOrPastItsDate(t *testing.T) {
	for name, tc := range map[string]struct {
		expires string
		row     []any
	}{
		"expired":        {"2027-01-14", []any{6, 14, "error", "expired on 2027-01-14, so it is not applied: renew it with a new date and reason, or delete it"}},
		"today":          {"2027-01-15", []any{6, 14, "warning", "expires today, on 2027-01-15: renew it, or let it lapse"}},
		"within-30-days": {"2027-02-14", []any{6, 14, "warning", "expires in 30 day(s), on 2027-02-14: renew it, or let it lapse"}},
		"tomorrow":       {"2027-01-16", []any{6, 14, "warning", "expires in 1 day(s), on 2027-01-16: renew it, or let it lapse"}},
		"long-past":      {"0001-01-01", []any{6, 14, "error", "expired on 0001-01-01, so it is not applied: renew it with a new date and reason, or delete it"}},
	} {
		t.Run(name, func(t *testing.T) {
			if rows := checked(t, strings.Replace(exclusionEntry, "2027-06-30", tc.expires, 1)); !reflect.DeepEqual(rows, [][]any{tc.row}) {
				t.Errorf("notes %v", rows)
			}
		})
	}
}

func Test31DaysAheadIsNotWarnedOf(t *testing.T) {
	for _, expires := range []string{"2027-02-15", "9999-12-31"} {
		if rows := checked(t, strings.Replace(exclusionEntry, "2027-06-30", expires, 1)); len(rows) != 0 {
			t.Errorf("notes %v", rows)
		}
	}
}

func TestARuleNamedThatThereIsNotIsAnErrorWithTheNearest(t *testing.T) {
	rows := checked(t, strings.Replace(exclusionEntry, "[group-added]", "[group-aded, remote-desktop, rdp, nothing-like]", 1))
	want := [][]any{
		{4, 13, "error", "no rule is named group-aded, by its id or its file name: did you mean group-added?"},
		{4, 25, "error", "remote-desktop does not map a column as one of its accounts, so nothing would be left out"},
		{4, 41, "error", "rdp does not map a column as one of its accounts, so nothing would be left out"},
		{4, 46, "error", "no rule is named nothing-like, by its id or its file name"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("notes %v", rows)
	}
}

// remote-desktop is one rule's id, and here another's file name: the exclusion is applied
// to both, so it is only a problem when neither maps an account.
func TestANameTwoRulesShareIsFineWhenEitherMapsTheKind(t *testing.T) {
	read := loadedExclusions(t, strings.Replace(exclusionEntry, "[group-added]", "[remote-desktop]", 1))
	rules := checkedRules(t)
	if rows := placedRows(CheckExclusions(read, rules, exclusionsToday)); len(rows) != 1 || !strings.Contains(rows[0][3].(string), "does not map") {
		t.Errorf("notes %v", rows)
	}
	other := specOf(t, "alert: {entity_mappings: {accounts: [{upn_column: AccountUpn}]}}")
	both := append(rules, RuleFile{filepath.Join("rules", "identity", "remote-desktop.yaml"), other})
	if found := CheckExclusions(read, both, exclusionsToday); len(found) != 0 {
		t.Errorf("notes %v", found)
	}
	slices.Reverse(both)
	if found := CheckExclusions(read, both, exclusionsToday); len(found) != 0 {
		t.Errorf("notes %v", found)
	}
}

func TestEveryRuleNeedsOneRuleThatMapsTheKind(t *testing.T) {
	text := strings.Replace(strings.Replace(exclusionEntry, "kind: accounts", "kind: urls", 1), "[group-added]", `["*"]`, 1)
	if rows := checked(t, text); !reflect.DeepEqual(rows, [][]any{{4, 12, "error", "no rule maps a column as one of its urls"}}) {
		t.Errorf("notes %v", rows)
	}
	if rows := checked(t, strings.Replace(exclusionEntry, "[group-added]", `["*"]`, 1)); len(rows) != 0 {
		t.Errorf("notes %v", rows)
	}
}

func TestColumnsMustBeMappedByARuleItAppliesTo(t *testing.T) {
	for text, want := range map[string][]any{
		exclusionEntry + "    columns: [TargetAccountUpn, AccountSid]\n":                             {7, 33, "error", "no rule it applies to maps AccountSid as one of its accounts"},
		exclusionEntry + "    columns: [AccountSid]\n":                                               {4, 13, "error", "group-added does not map AccountSid as one of its accounts, so nothing would be left out"},
		strings.Replace(exclusionEntry, "[group-added]", `["*"]`, 1) + "    columns: [DeviceName]\n": {4, 12, "error", "no rule maps DeviceName as one of its accounts"},
		exclusionEntry + "    columns: [AccountSid, Other]\n":                                        {4, 13, "error", "group-added does not map AccountSid or Other as one of its accounts, so nothing would be left out"},
	} {
		if rows := checked(t, text); !reflect.DeepEqual(rows, [][]any{want}) {
			t.Errorf("notes %v", rows)
		}
	}
}

// Asked of the Kusto emulator: tolower keeps the dotted capital I, and writes a capital
// sigma as the same small sigma at a word's end. Python's lower(), and Go's, do neither.
func TestAValueIsLoweredAsKustoLowersIt(t *testing.T) {
	text := "\u0130STANBUL \u039f\u0394\u039f\u03a3 STRA\u1e9eE"
	if lowered := Lowered(text); lowered != "\u0130stanbul \u03bf\u03b4\u03bf\u03c3 stra\u00dfe" || lowered == pythonLower(text) || lowered == strings.ToLower(text) {
		t.Errorf("lowered %q", lowered)
	}
}

func TestWithoutExclusionsAQueryIsUnchanged(t *testing.T) {
	if applied := ApplyExclusions("A\n", ""); applied != "A\n" {
		t.Errorf("applied %q", applied)
	}
	if line := ExclusionsWhere([]string{"a"}, map[string][]string{"hosts": {"H"}}, nil, exclusionsToday); line != "" {
		t.Errorf("line %q", line)
	}
	// Only what Terraform's \s trims is trimmed from the query's end.
	if applied := ApplyExclusions("A \t\r\n\f\v\u00a0\n", "| where x"); applied != "A \t\r\n\f\v\u00a0\n| where x" {
		t.Errorf("applied %q", applied)
	}
}

func TestEachColumnIsComparedOnceWithEveryValueInOrder(t *testing.T) {
	text := exclusionEntry + `  - kind: accounts
    values: ['Say "Hi"', SVC-Backup@contoso.com, b]
    rules: ["*"]
    reason: Every rule.
    expires: 2027-01-15
    columns: [B]
  - kind: accounts
    values: [gone]
    rules: ["*"]
    reason: Past its date.
    expires: 2027-01-14
  - kind: hosts
    values: [other]
    rules: [another-rule]
    reason: Another rule's.
    expires: 2027-06-30
`
	read := loadedExclusions(t, text)
	if len(read.Notes) != 0 || len(read.Exclusions) != 4 || len(ActiveExclusions(read.Exclusions, exclusionsToday)) != 3 {
		t.Fatalf("read %+v", read)
	}
	columns := map[string][]string{"accounts": {"B", "A"}, "hosts": {"H"}}
	want := `| where tolower(tostring(A)) !in (@"svc-backup@contoso.com") and ` +
		`tolower(tostring(B)) !in (@"b", @"say ""hi""", @"svc-backup@contoso.com")`
	if line := ExclusionsWhere([]string{"id", "group-added"}, columns, read.Exclusions, exclusionsToday); line != want {
		t.Errorf("line %s", line)
	}
	if line := ExclusionsWhere([]string{"other"}, map[string][]string{"hosts": {"H"}}, read.Exclusions, exclusionsToday); line != "" {
		t.Errorf("line %s", line)
	}
}
