package copilot

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

func queriesOf(t *testing.T, target string, paths ...string) []Query {
	t.Helper()
	found, err := FindQueries(paths, target)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestKQLFilesAndManifestsAreFoundInFolders(t *testing.T) {
	folder := folderOf(t, "agents", copilotfake.Files{
		"a/one.kql": "T | take 1", ".hidden/two.kql": "T", "b/.three.kql": "T", "b/agent.yaml": copilotfake.SecurityCopilot, "b/notes.yaml": "a: 1\n",
		"b/broken.yaml": "a: [\n", "readme.md": "x",
	})
	found := []string{}
	for _, query := range queriesOf(t, AutoTables, folder+"/") {
		found = append(found, query.Name+" in "+strings.TrimPrefix(query.Path, folder))
	}
	if !reflect.DeepEqual(found, []string{"one in " + filepath.FromSlash("/a/one.kql"), "RecentSignIns in " + filepath.FromSlash("/b/agent.yaml")}) {
		t.Errorf("found %q", found)
	}
	// The folder given may itself be in a hidden one.
	if hidden := queriesOf(t, AutoTables, filepath.Join(folder, ".hidden")); len(hidden) != 1 {
		t.Errorf("found %+v", hidden)
	}
}

func TestAPathThatHoldsNoQueriesIsRefused(t *testing.T) {
	folder := folderOf(t, "agents", copilotfake.Files{"notes.yaml": "a: 1\n", "broken.yaml": "a: [\n", "bytes.kql": "\xff"})
	for name, want := range map[string]string{
		"missing": "does not exist", "notes.yaml": "is not a Security Copilot manifest", "broken.yaml": "cannot be read: ", "bytes.kql": "is not UTF-8 text",
	} {
		found, err := FindQueries([]string{filepath.Join(folder, name)}, AutoTables)
		if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %+v, %v", name, found, err)
		}
	}
	if _, err := FindQueries(nil, "splunk"); err == nil || err.Error() != "target is one of auto, defender, sentinel, none" {
		t.Errorf("another target: %v", err)
	}
}

func TestAKQLFileRunsOnTheTablesOfItsProduct(t *testing.T) {
	for _, tc := range []struct{ name, text, target, want string }{
		{"alerts.defender.kql", "IdentityInfo", AutoTables, DefenderTables}, {"identities.sentinel.kql", "IdentityInfo", AutoTables, SentinelTables},
		{"identities.Sentinel.kql", "IdentityInfo", AutoTables, SentinelTables},
		{"a.kql", "DeviceTvmSoftwareInventory | take 1", AutoTables, DefenderTables}, {"a.kql", "DeviceProcessEvents | take 1", AutoTables, DefenderTables},
		{"a.kql", "SigninLogs | take 1", AutoTables, SentinelTables}, {"a.kql", "IdentityInfo | take 1", AutoTables, DefenderTables},
		{"a.kql", "SigninLogs | join DeviceTvmSoftwareInventory on X", AutoTables, DefenderTables}, {"a.kql", "MyTable", AutoTables, DefenderTables},
		{"defender.kql", "SigninLogs", AutoTables, SentinelTables}, {"a.kql", "SigninLogs", NoTables, NoTables},
	} {
		folder := folderOf(t, "queries", copilotfake.Files{tc.name: tc.text})
		if found := queriesOf(t, tc.target, filepath.Join(folder, tc.name)); len(found) != 1 || found[0].Tables != tc.want {
			t.Errorf("%s: %s: %+v, want %s", tc.name, tc.text, found, tc.want)
		}
	}
	folder := folderOf(t, "queries", copilotfake.Files{"a.kql": "\n"})
	path := filepath.Join(folder, "a.kql")
	if found := queriesOf(t, AutoTables, path); !reflect.DeepEqual(found[0].Problems, []string{path + ": the file holds no query"}) {
		t.Errorf("an empty file: %+v", found)
	}
}

func TestAManifestsKQLSkillsWithTheirTargetsAndDefaults(t *testing.T) {
	text := securityManifestWith(t,
		set("1d", kqlAt, "Inputs", 1, "DefaultValue"), set("[{Name: One, Description: x}]", nil, "SkillGroups", 2, "Skills"),
		set("API", nil, "SkillGroups", 2, "Format"),
		set("{Name: Remote, Settings: {Target: Defender, TemplateUrl: 'https://x/q.kql'}}", nil, "SkillGroups", 1, "Skills", 1), set("x", nil, "SkillGroups", 1, "Skills", 2),
		set("x", nil, "SkillGroups", 3), set("{Format: Kql, Skills: [x, {Inputs: [{Name: Number, DefaultValue: 5}, {Name: Flag, DefaultValue: true}, {Name: List, DefaultValue: []}, "+
			"{DefaultValue: x}], Settings: {Target: Kusto, Template: T}}]}", nil, "SkillGroups", 4))
	path := filepath.Join(folderOf(t, "agents", copilotfake.Files{"agent.yaml": text}), "agent.yaml")
	found := queriesOf(t, AutoTables, path)
	named := []string{}
	for _, query := range found {
		named = append(named, query.Name+" on "+query.Tables)
	}
	if want := []string{"RecentSignIns on sentinel", "Remote on defender", "skill ['SkillGroups', 4, 'Skills', 1] on none"}; !reflect.DeepEqual(named, want) {
		t.Fatalf("found %q", named)
	}
	if !reflect.DeepEqual(found[0].Defaults, map[string]string{"Lookback": "1d"}) || !reflect.DeepEqual(found[2].Defaults, map[string]string{"Number": "5", "Flag": "true"}) {
		t.Errorf("defaults %v and %v", found[0].Defaults, found[2].Defaults)
	}
	if !strings.HasPrefix(found[0].Text, "SigninLogs\n") || found[0].Source.Line < 2 {
		t.Errorf("read %+v", found[0])
	}
	if !strings.HasSuffix(found[1].Problems[0], "Remote has no Template to test (a TemplateUrl or TemplateFile is read when the skill runs)") {
		t.Errorf("problems %q", found[1].Problems)
	}
}

func TestTablesAreAWorkspacesOrDefendersOrNoneWithExtraOnTop(t *testing.T) {
	extra := detections.Tables{{Name: "MyTable", Columns: []detections.Column{{Name: "A", Type: "string"}}}}
	if none := KnownTables(NoTables, extra); !reflect.DeepEqual(none.Names(), []string{"MyTable"}) {
		t.Errorf("none: %v", none.Names())
	}
	defender, sentinel := KnownTables(DefenderTables, extra), KnownTables(SentinelTables, nil)
	ours, _ := defender.Get("IdentityInfo")
	defenders, _ := detections.DefenderTables().Get("IdentityInfo")
	if !reflect.DeepEqual(ours, defenders) || !defender.Has("SigninLogs") || !defender.Has("MyTable") || sentinel.Has("DeviceTvmSoftwareInventory") {
		t.Error("Defender's tables have a workspace's beside them, and a workspace's not all of Defender's")
	}
	inDefender, _ := defender.Get("DeviceProcessEvents")
	inSentinel, _ := sentinel.Get("DeviceProcessEvents")
	// Azure Monitor's reference lists TimeGenerated, and no Timestamp, for the workspace copy.
	if !inDefender.Has("Timestamp") || !inSentinel.Has("TimeGenerated") || inSentinel.Has("Timestamp") {
		t.Errorf("DeviceProcessEvents: %v and %v", inDefender.ColumnNames(), inSentinel.ColumnNames())
	}
}

// loaded is the query kustofake writes with its tests, or others in their place, on the
// tables beside it.
func loaded(t *testing.T, folder, tests, query string, cases ...string) detections.RuleTests {
	t.Helper()
	paths := kustofake.WriteQueries(t, folder, tests)
	if query != "" {
		copilotfake.Files{"open-incidents.kql": query}.Folder(t, paths.Folder)
	}
	extra, err := detections.ReadTables(paths.Tables)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := LoadQueryTests(queriesOf(t, NoTables, paths.Folder), paths.Tests, extra, cases)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Suite) != 1 || !reflect.DeepEqual(groups[0].Known.Names(), []string{"incidents"}) {
		t.Fatalf("loaded %+v", groups)
	}
	return groups[0].Suite[0]
}

func TestEachCaseRunsTheQueryWithItsInputsFilled(t *testing.T) {
	rule := loaded(t, t.TempDir(), "", "")
	if len(rule.Problems) > 0 || len(rule.Cases) != 2 {
		t.Fatalf("loaded %+v", rule)
	}
	for _, found := range rule.Cases {
		if line := strings.Split(found.Query, "\n")[2]; line != "| where CreatedTime > ago(24h)" {
			t.Errorf("%s runs %q", found.Name, line)
		}
	}
	if rule := loaded(t, t.TempDir(), "", "", "Open incidents by severity"); len(rule.Cases) != 1 {
		t.Errorf("one case asked for: %+v", rule.Cases)
	}
	// A query with no input runs as it is written.
	tests := "cases:\n  - name: a\n    expect: no_rows\n"
	if rule := loaded(t, t.TempDir(), tests, "incidents"); len(rule.Problems) > 0 || rule.Cases[0].Query != "" || rule.Query != "incidents" {
		t.Errorf("no input: %+v", rule)
	}
}

func TestADefaultFillsWhatACaseLeavesOut(t *testing.T) {
	folder := folderOf(t, "agents", copilotfake.Files{
		"agent.yaml":               securityManifestWith(t, set("1d", kqlAt, "Inputs", 1, "DefaultValue")),
		"tests/RecentSignIns.yaml": "cases:\n  - name: a\n    inputs: {Account: ana}\n    expect: no_rows\n",
	})
	groups, err := LoadQueryTests(queriesOf(t, AutoTables, filepath.Join(folder, "agent.yaml")), filepath.Join(folder, "tests"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rule := groups[0].Suite[0]
	if len(rule.Problems) > 0 || !strings.Contains(rule.Cases[0].Query, "ago(1d)") || !strings.Contains(rule.Cases[0].Query, "=~ 'ana'") {
		t.Errorf("loaded %+v", rule)
	}
}

func TestACaseThatLeavesAPlaceholderEmptyOrNamesAnotherIsAProblem(t *testing.T) {
	folder := t.TempDir()
	rule := loaded(t, folder, `cases:
  - {name: empty, expect: no_rows}
  - {name: misspelt, inputs: {LookbackHour: 1}, expect: no_rows}
  - {name: fine, inputs: {LookbackHours: 1}, expect: no_rows}
`, "")
	if len(rule.Cases) != 1 || rule.Cases[0].Name != "fine" {
		t.Errorf("cases %+v", rule.Cases)
	}
	at := filepath.Join(folder, "tests", "open-incidents.yaml")
	const empty = "gives no value for {{LookbackHours}}: add it to the case's inputs"
	want := []string{at + ": case 'empty': " + empty, at + ": case 'misspelt': " + empty,
		at + ": case 'misspelt': the query has no {{LookbackHour}}; did you mean LookbackHours?"}
	if !reflect.DeepEqual(rule.Problems, want) {
		t.Errorf("problems %q", rule.Problems)
	}
}

func TestAQueryNotRenderedYetIsAProblemWhereItIs(t *testing.T) {
	folder := t.TempDir()
	rule := loaded(t, folder, "", "let é = 1; {{LookbackHours}}\nxé {{dataset:incidents}}\n")
	want := filepath.Join(folder, "queries", "open-incidents.kql") + ":2:4: {{dataset:incidents}} is not an input: render the query in test mode first"
	if rule.Query != "" || !reflect.DeepEqual(rule.Problems, []string{want}) {
		t.Errorf("problems %q", rule.Problems)
	}
	// One written on one line in a manifest is placed where its Template starts.
	path := filepath.Join(folderOf(t, "agents", copilotfake.Files{"agent.yaml": "Descriptor: {}\nSkillGroups:\n  - Format: KQL\n    Skills:\n" +
		"      - Name: One\n        Settings: {Template: \"T | {{ a b }}\"}\n"}), "agent.yaml")
	groups, err := LoadQueryTests(queriesOf(t, AutoTables, path), folder, nil, nil)
	if err != nil || !strings.HasPrefix(groups[0].Suite[0].Problems[0], path+":6:30: {{a b}} is not an input") {
		t.Errorf("loaded %+v, %v", groups, err)
	}
}

func TestTwoQueriesOfOneNameAndGroupsByTables(t *testing.T) {
	folder := folderOf(t, "queries", copilotfake.Files{"a/q.kql": "SigninLogs", "b/q.kql": "DeviceTvmSoftwareInventory", "c/r.kql": "SigninLogs", "tests/x.yaml": ""})
	groups, err := LoadQueryTests(queriesOf(t, AutoTables, folder), filepath.Join(folder, "tests"), nil, nil)
	if err != nil || len(groups) != 2 || len(groups[0].Suite) != 2 || len(groups[1].Suite) != 1 {
		t.Fatalf("loaded %+v, %v", groups, err)
	}
	if said := groups[0].Suite[0].Problems[0]; !strings.HasSuffix(said, "another query is named q too, and a query's tests are found by its name") {
		t.Errorf("said %s", said)
	}
}

func TestFillLeavesAPlaceholderItHasNoValueFor(t *testing.T) {
	if got := fill("{{ A }} and {{B}} and {{\n}} é", map[string]string{"A": "$1"}); got != "$1 and {{B}} and {{\n}} é" {
		t.Errorf("filled %q", got)
	}
}
