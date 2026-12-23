package copilot

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// change is the value at a path of a Security Copilot manifest that passes, made another.
type change struct {
	held any
	path []any
}

// where the parts of the manifest are.
var (
	descriptorAt = []any{"Descriptor"}
	agentAt      = []any{"SkillGroups", 0, "Skills", 0}
	kqlAt        = []any{"SkillGroups", 1, "Skills", 0}
	definitionAt = []any{"AgentDefinitions", 0}
	triggerAt    = []any{"AgentDefinitions", 0, "Triggers", 0}
)

func set(held any, at []any, path ...any) change {
	return change{held, append(slices.Clone(at), path...)}
}

// securityManifestWith is the manifest that passes with each change made to it.
func securityManifestWith(t *testing.T, changes ...change) string {
	t.Helper()
	text := copilotfake.SecurityCopilot
	for _, one := range changes {
		text = edited(t, text, one.held, one.path...)
	}
	return text
}

func inManifest(t *testing.T, store bool, text string) []Finding {
	t.Helper()
	return validated(t, store, filepath.Join(folderOf(t, "agents", copilotfake.Files{"agent.yaml": text}), "agent.yaml"))
}

func TestASecurityCopilotManifestThatKeepsTheRules(t *testing.T) {
	for _, store := range []bool{false, true} {
		if found := inManifest(t, store, copilotfake.SecurityCopilot); len(found) > 0 {
			t.Errorf("store %t: %+v", store, found)
		}
	}
}

func TestASecurityCopilotManifestThatCannotBeRead(t *testing.T) {
	for text, want := range map[string]string{"Descriptor: [\n": "parse", "Descriptor: 1\n": "sc-shape"} {
		if found := inManifest(t, false, text); len(found) != 1 || found[0].Rule != want {
			t.Errorf("%q: %+v", text, found)
		}
	}
	noted, held := &report{}, newBundle("agents")
	held.add("a.yaml", []byte("- Descriptor\n"))
	if manifest := checkSecurityCopilot(held, "a.yaml", noted, false); manifest != nil || len(noted.findings) != 1 || noted.findings[0].Rule != "sc-shape" {
		t.Errorf("a list: %+v, %+v", manifest, noted.findings)
	}
}

func TestEachRuleFailsWhatBreaksIt(t *testing.T) {
	for name, tc := range map[string]struct {
		change
		rule string
	}{
		"no name":               {set(dropped, descriptorAt, "Name"), "sc-name $.Descriptor.Name"},
		"name with @":           {set("LDO@x", descriptorAt, "Name"), "sc-name $.Descriptor.Name"},
		"no description":        {set("''", descriptorAt, "Description"), "sc-required"},
		"settings not a list":   {set("{}", descriptorAt, "Settings"), "sc-shape"},
		"setting with no name":  {set("{Label: x}", descriptorAt, "Settings", 0), "sc-required"},
		"two auth schemes":      {set("[None, Basic]", descriptorAt, "SupportedAuthTypes"), "sc-auth"},
		"unknown auth":          {set("[Magic]", descriptorAt, "SupportedAuthTypes"), "sc-auth"},
		"auth not a list":       {set("None", descriptorAt, "SupportedAuthTypes"), "sc-shape"},
		"groups not a list":     {set("{}", nil, "SkillGroups"), "sc-shape"},
		"group not a map":       {set("x", nil, "SkillGroups", 0), "sc-shape"},
		"unknown format":        {set("Python", nil, "SkillGroups", 0, "Format"), "sc-format"},
		"no skills":             {set("[]", nil, "SkillGroups", 1, "Skills"), "sc-required"},
		"skill not a map":       {set("x", nil, "SkillGroups", 1, "Skills", 1), "sc-shape"},
		"skill with no name":    {set(dropped, kqlAt, "Name"), "sc-name"},
		"skill with a period":   {set("Recent.SignIns", kqlAt, "Name"), "sc-name"},
		"skill name taken":      {set("TriageAgent", kqlAt, "Name"), "sc-name"},
		"inputs not a list":     {set("{}", kqlAt, "Inputs"), "sc-shape"},
		"input with no name":    {set("{Description: x}", kqlAt, "Inputs", 0), "sc-name"},
		"no instructions":       {set("{}", agentAt, "Settings"), "sc-settings"},
		"bad interfaces":        {set("[Chat]", agentAt, "Interfaces"), "sc-shape"},
		"no target":             {set(dropped, kqlAt, "Settings", "Target"), "sc-target"},
		"unknown target":        {set("Splunk", kqlAt, "Settings", "Target"), "sc-target"},
		"no template":           {set(dropped, kqlAt, "Settings", "Template"), "sc-template"},
		"two templates":         {set("https://x", kqlAt, "Settings", "TemplateUrl"), "sc-template"},
		"long template":         {set(strings.Repeat("x", 80_001), kqlAt, "Settings", "Template"), "sc-size"},
		"no Sentinel setting":   {set(dropped, kqlAt, "Settings", "WorkspaceName"), "sc-settings"},
		"definitions empty":     {set("[]", nil, "AgentDefinitions"), "sc-shape"},
		"definition not a map":  {set("x", definitionAt), "sc-shape"},
		"definition name":       {set("Triage Agent", definitionAt, "Name"), "sc-name"},
		"no publisher":          {set(dropped, definitionAt, "Publisher"), "sc-required"},
		"no required":           {set(dropped, definitionAt, "RequiredSkillsets"), "sc-required"},
		"not its own":           {set("[Other]", definitionAt, "RequiredSkillsets"), "sc-skillsets"},
		"bad constraint":        {set("One", definitionAt, "AgentSingleInstanceConstraint"), "sc-shape"},
		"no triggers":           {set("[]", definitionAt, "Triggers"), "sc-required"},
		"trigger not a map":     {set("x", triggerAt), "sc-shape"},
		"trigger name":          {set("A b", triggerAt, "Name"), "sc-name"},
		"no process skill":      {set(dropped, triggerAt, "ProcessSkill"), "sc-required"},
		"bad cadence":           {set("-1", triggerAt, "DefaultPeriodSeconds"), "sc-cadence"},
		"cadence a flag":        {set("true", triggerAt, "DefaultPeriodSeconds"), "sc-cadence"},
		"no dot":                {set("TriageAgent", triggerAt, "ProcessSkill"), "sc-reference"},
		"no such skill":         {set("LDO.TriageAgent.Nope", triggerAt, "ProcessSkill"), "sc-reference"},
		"another skillset's":    {set("Other.Skill", triggerAt, "FetchSkill"), "sc-reference"},
		"children not a list":   {set("x", agentAt, "ChildSkills"), "sc-shape"},
		"unknown child":         {set("[Nope]", agentAt, "ChildSkills"), "sc-reference"},
		"unknown placeholder":   {set("'T | take {{Count}}'", kqlAt, "Settings", "Template"), "sc-placeholder"},
		"rendered placeholder":  {set("'{{dataset:x}}'", kqlAt, "Settings", "Template"), "sc-placeholder"},
		"placeholder in a list": {set("{Rows: ['{{Nope}}']}", kqlAt, "Settings", "Extra"), "sc-placeholder $.SkillGroups[1].Skills[0].Settings.Extra.Rows[0]"},
	} {
		rule, path, _ := strings.Cut(tc.rule, " ")
		found := inManifest(t, false, securityManifestWith(t, tc.change))
		if !slices.ContainsFunc(found, func(one Finding) bool {
			return one.Level == Fail && one.Rule == rule && (path == "" || one.Path == path)
		}) {
			t.Errorf("%s: %+v", name, found)
		}
	}
}

func TestWhatIsOnlyWorthSaying(t *testing.T) {
	for name, tc := range map[string]struct {
		changes []change
		want    string
	}{
		"unknown top key":    {[]change{set("1", nil, "Extra")}, "WARN sc-shape"},
		"top-level settings": {[]change{set("{HistoryPassDownMode: x}", nil, "Settings")}, "INFO sc-shape"},
		"space in skillset": {[]change{set("LDO Triage", descriptorAt, "Name"), set("[LDO Triage]", definitionAt, "RequiredSkillsets"),
			set("LDO Triage.TriageAgent", triggerAt, "ProcessSkill")}, "WARN sc-name"},
		"no display name":    {[]change{set(dropped, descriptorAt, "DisplayName")}, "WARN sc-recommended"},
		"skill description":  {[]change{set(dropped, kqlAt, "Description")}, "WARN sc-recommended"},
		"no interfaces":      {[]change{set(dropped, agentAt, "Interfaces")}, "WARN sc-recommended"},
		"agent spelt Agent":  {[]change{set("Agent", nil, "SkillGroups", 0, "Format")}, "INFO sc-spelling"},
		"KQL spelt Kql":      {[]change{set("Kql", nil, "SkillGroups", 1, "Format")}, "WARN sc-spelling"},
		"both cadences":      {[]change{set("0", triggerAt, "DefaultPollPeriodSeconds")}, "WARN sc-cadence"},
		"the portal's":       {[]change{set("0", triggerAt, "DefaultPollPeriodSeconds"), set(dropped, triggerAt, "DefaultPeriodSeconds")}, "INFO sc-spelling"},
		"APIKey":             {[]change{set("[APIKey]", descriptorAt, "SupportedAuthTypes")}, "INFO sc-spelling"},
		"authorization":      {[]change{set("{Type: APIKey}", descriptorAt, "Authorization")}, "INFO sc-spelling"},
		"no definitions":     {[]change{set(dropped, nil, "AgentDefinitions")}, "INFO sc-shape"},
		"another's children": {[]change{set("[RecentSignIns, Other.Lookup, Lookup, 3]", agentAt, "ChildSkills"), set("[LDO.TriageAgent, Other]", definitionAt, "RequiredSkillsets")}, ""},
	} {
		found := ruled(inManifest(t, false, securityManifestWith(t, tc.changes...)))
		if tc.want == "" && len(found) > 0 || tc.want != "" && !slices.Contains(found, tc.want) {
			t.Errorf("%s: %v", name, found)
		}
		if slices.ContainsFunc(found, func(one string) bool { return strings.HasPrefix(one, Fail) }) {
			t.Errorf("%s fails: %v", name, found)
		}
	}
}

func TestTwoAgentDefinitionsFail(t *testing.T) {
	definition := listAt(objectOf(read(t, copilotfake.SecurityCopilot)), "AgentDefinitions")[0]
	found := placesOf(inManifest(t, false, securityManifestWith(t, set(definition, nil, "AgentDefinitions", 1))))
	if !slices.Contains(found, place{Fail, "sc-shape", "$.AgentDefinitions"}) {
		t.Errorf("found %v", found)
	}
}

func TestAnInteractiveAgentsPromptSkill(t *testing.T) {
	interactive := []change{
		set("[InteractiveAgent]", agentAt, "Interfaces"), set("[{Name: UserRequest, Description: What the user asks.}]", agentAt, "Inputs"),
		set("LDO.TriageAgent.TriageAgent", definitionAt, "PromptSkill"),
	}
	if found := inManifest(t, false, securityManifestWith(t, interactive...)); len(found) > 0 {
		t.Errorf("found %+v", found)
	}
	wrong := append(interactive, set("[Agent]", agentAt, "Interfaces"), set("[{Name: Ask}]", agentAt, "Inputs"))
	found := slices.DeleteFunc(ruled(inManifest(t, false, securityManifestWith(t, wrong...))), func(one string) bool { return !strings.HasPrefix(one, Fail) })
	if !reflect.DeepEqual(found, []string{"FAIL sc-interactive", "FAIL sc-interactive"}) {
		t.Errorf("found %v", found)
	}
	another := securityManifestWith(t, set("Other.Skill", definitionAt, "PromptSkill"), set("[LDO.TriageAgent, Other]", definitionAt, "RequiredSkillsets"))
	if found := inManifest(t, false, another); len(found) > 0 {
		t.Errorf("another's: %+v", found)
	}
}

func TestEachFormatNeedsItsSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		group string
		want  []string
	}{
		"MCP, two short": {"{Format: MCP, Settings: {Endpoint: 'https://x', UseStreamableHttp: true, UsePluginAuth: true}}", []string{"FAIL sc-settings"}},
		"MCP, no scope":  {"{Format: MCP, Settings: {Endpoint: 'https://x', UseStreamableHttp: true, UsePluginAuth: false, AllowedTools: []}}", []string{"FAIL sc-settings"}},
		"MCP": {"{Format: MCP, Settings: {Endpoint: 'https://x', UseStreamableHttp: true, UsePluginAuth: false, AllowedTools: [], TokenScope: 'api://x/.default'}}",
			nil},
		"API":              {"{Format: API, Settings: {OpenApiSpecUrl: 'https://x/openapi.yaml'}}", nil},
		"API, another way": {"{Format: API, Settings: {OpenApiSpecURL: 'https://x/openapi.yaml'}}", []string{"INFO sc-spelling"}},
		"API, none":        {"{Format: API, Skills: [{Name: Extra, Description: x}]}", []string{"FAIL sc-settings"}},
		"GPT, no model":    {"{Format: GPT, Skills: [{Name: Extra, Description: x, Inputs: [{Name: Text}], Settings: {Template: 'Summarise {{Text}}'}}]}", []string{"FAIL sc-settings"}},
		"GPT, no package":  {"{Format: GPT, Skills: [{Name: Extra, Description: x, Settings: {ModelName: gpt-4.1, TemplateFile: a.txt}}]}", []string{"FAIL sc-template"}},
		"GPT, a package":   {"{Format: GPT, Settings: {PackageUrl: 'https://x/p.zip'}, Skills: [{Name: Extra, Description: x, Settings: {ModelName: gpt-4o, TemplateFile: s.txt}}]}", nil},
		"GPT, a new model": {"{Format: GPT, Skills: [{Name: Extra, Description: x, Settings: {ModelName: gpt-5, Template: x}}]}", []string{"WARN sc-settings"}},
		"LogicApp":         {"{Format: LogicApp, Skills: [{Name: Extra, Description: x, Settings: {SubscriptionId: s, ResourceGroup: g, WorkflowName: w}}]}", []string{"FAIL sc-settings"}},
		"KQL on Kusto":     {"{Format: KQL, Skills: [{Name: Extra, Description: x, Settings: {Target: Kusto, Template: T, Cluster: c}}]}", []string{"FAIL sc-settings"}},
	} {
		if found := ruled(inManifest(t, false, securityManifestWith(t, set(tc.group, nil, "SkillGroups", 2)))); strings.Join(found, ", ") != strings.Join(tc.want, ", ") {
			t.Errorf("%s: %v, want %v", name, found, tc.want)
		}
	}
}

func TestAPluginWithNoSettingsOrSkillGroups(t *testing.T) {
	found := placesOf(inManifest(t, false, `{"Descriptor": {"Name": "LDO.Lookup", "Description": "Looks things up."}}`))
	sayPlaces(t, "a plugin", found, []place{{Warn, "sc-recommended", "$.Descriptor.DisplayName"}, {Info, "sc-shape", ""}})
}

func TestPlaceholdersAndInputNames(t *testing.T) {
	if got := placeholders("{{ A }} {{B}} {{A}}"); !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Errorf("placeholders %v", got)
	}
	for text, want := range map[string][]string{"{Inputs: x}": nil, "{Inputs: [{Name: A}, B, {Name: 1}]}": {"A"}} {
		if got := inputNames(read(t, text).(value.Object)); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: %v", text, got)
		}
	}
}
