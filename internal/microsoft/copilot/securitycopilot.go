package copilot

// Security Copilot agent manifests (YAML or JSON with a Descriptor), checked offline.
//
// Microsoft publishes no schema for these, so the rules are those its manifest reference and
// samples state (learn.microsoft.com/en-us/copilot/security/developer/agent-manifest, and
// the pages beside it):
//
//   - the shape: Descriptor, SkillGroups, AgentDefinitions (one at most), with the keys each
//     needs;
//   - names: a skillset's Descriptor.Name has none of / , \ ? # @ (whitespace, which the
//     reference forbids and a sample of Microsoft's has, is a Warn); a skill's and an
//     agent's Name have no whitespace and no period;
//   - each Format and the settings it needs (KQL its Target and one template source,
//     Sentinel's workspace settings; MCP its four; LogicApp its workflow), templates 80,000
//     characters at most;
//   - references (FetchSkill, ProcessSkill, PromptSkill, ChildSkills) resolve:
//     Skillset.Skill, the skillset this one or one in RequiredSkillsets, which names this
//     manifest's own Descriptor.Name;
//   - an interactive agent's prompt skill is an AGENT skill for InteractiveAgent with one
//     input, UserRequest;
//   - every {{Name}} in a skill's settings is one of its inputs, or a Descriptor.Settings
//     name asked at setup; one authentication scheme.
//
// Where Microsoft writes a key two ways (AGENT and Agent, DefaultPeriodSeconds and
// DefaultPollPeriodSeconds, OpenApiSpecUrl and OpenApiSpecURL, ApiKey and APIKey), either is
// taken and an Info says which was found.

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

const (
	maxTemplate      = 80_000
	interactiveInput = "UserRequest"
)

var (
	// formats is each format as the reference spells it, in the order messages list them.
	formats = []string{"API", "GPT", "AGENT", "KQL", "LogicApp", "MCP"}
	// formatSpellings is the spellings of a format that Microsoft writes, the reference's
	// first, for one it writes two ways.
	formatSpellings = map[string][]string{"AGENT": {"AGENT", "Agent"}}
	kqlTargets      = []string{"Defender", "Sentinel", "SentinelDataLake", "LogAnalytics", "Kusto"}
	targetSettings  = map[string][]string{
		"Sentinel": {"TenantId", "SubscriptionId", "ResourceGroupName", "WorkspaceName"},
		"Kusto":    {"Cluster", "Database"},
	}
	mcpSettings      = []string{"Endpoint", "UseStreamableHttp", "UsePluginAuth", "AllowedTools"}
	logicAppSettings = []string{"SubscriptionId", "ResourceGroup", "WorkflowName", "TriggerName"}
	templateSources  = []string{"Template", "TemplateUrl", "TemplateFile"}
	gptModels        = []string{"gpt-4.1", "gpt-4o"}
	skillInterfaces  = []string{"Agent", "InteractiveAgent"}
	constraints      = []string{"None", "Workspace", "Tenant"}
	authTypes        = []string{
		"None", "Basic", "ApiKey", "ServiceHttp", "OAuthAuthorizationCodeFlow", "OAuthClientCredentialsFlow",
		"OAuthPasswordGrantFlow", "AAD", "AADDelegated",
	}
	cadenceKeys    = []string{"DefaultPeriodSeconds", "DefaultPollPeriodSeconds"}
	definitionKeys = []string{"DisplayName", "Description", "Publisher", "Product"}
	manifestKeys   = []string{"Descriptor", "SkillGroups", "AgentDefinitions", "Settings", "WorkspaceId"}

	placeholderForm = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)
	inputName       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// skillEntry is a skill of a manifest: its name, where it is, its group's format and the
// skill itself.
type skillEntry struct {
	name   string
	where  value.Path
	format string
	skill  value.Object
}

// securityManifest is a Security Copilot manifest as read: its document, where findings about it
// go, its skillset name, the setting names asked at setup, its skills in order, each name
// once, and the skillsets its agent requires.
type securityManifest struct {
	document value.Object
	file     fileReport
	name     string
	settings map[string]bool
	skills   []skillEntry
	required []string
	// openGroups is whether it has skill groups whose skills are not listed (API, MCP): a
	// child skill may be one of theirs.
	openGroups bool
}

// find is the skill named name, and whether the manifest has one.
func (m *securityManifest) find(name string) (value.Object, bool) {
	at := slices.IndexFunc(m.skills, func(found skillEntry) bool { return found.name == name })
	if at < 0 {
		return nil, false
	}
	return m.skills[at].skill, true
}

// keep adds a skill, in the place of one of its name when there is one.
func (m *securityManifest) keep(entry skillEntry) {
	at := slices.IndexFunc(m.skills, func(found skillEntry) bool { return found.name == entry.name })
	if at < 0 {
		m.skills = append(m.skills, entry)
		return
	}
	m.skills[at] = entry
}

// checkSecurityCopilot checks the manifest path of a package; with store, against the
// Security Store's rules too. It gives the manifest as read, or nothing when it cannot be.
func checkSecurityCopilot(from *bundle, path string, report *report, store bool) *securityManifest {
	file := report.file(from.name(path))
	document, isRead := oneDocument(from, path, file)
	if !isRead {
		return nil
	}
	if _, isObject := at(objectOf(document), "Descriptor").(value.Object); !isObject {
		file.fail(nil, "sc-shape", "a Security Copilot manifest is a map with a Descriptor")
		return nil
	}
	manifest := &securityManifest{document: objectOf(document), file: file}
	manifest.topLevel()
	manifest.descriptor()
	for _, definition := range objectsAt(manifest.document, "AgentDefinitions") {
		for _, item := range listAt(definition, "RequiredSkillsets") {
			if name, isText := item.(string); isText {
				manifest.required = append(manifest.required, name)
			}
		}
	}
	manifest.skillGroups()
	manifest.agentDefinitions()
	manifest.childSkills()
	manifest.placeholders()
	if store {
		checkForSecurityStore(manifest)
	}
	return manifest
}

func (m *securityManifest) topLevel() {
	for _, pair := range m.document {
		if !slices.Contains(manifestKeys, pair.Key) {
			m.file.warn(value.Path{pair.Key}, "sc-shape", pair.Key+" is not a key a manifest has")
		}
	}
	for _, key := range []string{"Settings", "WorkspaceId"} {
		if m.document.Has(key) {
			m.file.info(value.Path{key}, "sc-shape", key+" is in Microsoft's samples and not in its reference: "+
				"what upload does with it is not documented")
		}
	}
}

func (m *securityManifest) descriptor() {
	where, descriptor := value.Path{"Descriptor"}, objectAt(m.document, "Descriptor")
	m.name, _ = textAt(descriptor, "Name")
	switch {
	case m.name == "":
		m.file.fail(where.With("Name"), "sc-name", "Descriptor needs a Name")
	case strings.ContainsAny(m.name, `/,\?#@`):
		m.file.fail(where.With("Name"), "sc-name", pytext.Repr(m.name)+` has one of / , \ ? # @`)
	case strings.ContainsFunc(m.name, util.PythonSpace):
		m.file.warn(where.With("Name"), "sc-name", pytext.Repr(m.name)+
			" has whitespace: the reference forbids it, though one of Microsoft's samples has it")
	}
	if !filled(at(descriptor, "Description")) {
		m.file.fail(where.With("Description"), "sc-required", "Descriptor needs a Description")
	}
	if !filled(at(descriptor, "DisplayName")) {
		m.file.warn(where.With("DisplayName"), "sc-recommended", "has no DisplayName, which the portal finds agents by")
	}
	m.settingNames(at(descriptor, "Settings"), where.With("Settings"))
	m.authentication(descriptor)
}

func (m *securityManifest) settingNames(settings any, where value.Path) {
	m.settings = map[string]bool{}
	list, isList := settings.([]any)
	if settings != nil && !isList {
		m.file.fail(where, "sc-shape", "Settings is a list of settings")
	}
	for number, setting := range list {
		name, _ := textAt(objectOf(setting), "Name")
		if name == "" {
			m.file.fail(where.With(number), "sc-required", "a setting needs a Name")
			continue
		}
		m.settings[name] = true
	}
}

func (m *securityManifest) authentication(descriptor value.Object) {
	where := value.Path{"Descriptor", "SupportedAuthTypes"}
	supported := at(descriptor, "SupportedAuthTypes")
	list, isList := supported.([]any)
	if supported != nil && !isList {
		m.file.fail(where, "sc-shape", "SupportedAuthTypes is a list")
	}
	if len(list) > 1 {
		m.file.fail(where, "sc-auth", "an agent has one authentication scheme, not several")
	}
	for number, held := range list {
		m.authType(held, where.With(number))
	}
	if authorization, isObject := at(descriptor, "Authorization").(value.Object); isObject {
		m.authType(at(authorization, "Type"), value.Path{"Descriptor", "Authorization", "Type"})
	}
}

func (m *securityManifest) authType(held any, where value.Path) {
	if held == any("APIKey") {
		m.file.info(where, "sc-spelling", "APIKey: Microsoft writes ApiKey too; either is taken")
	} else if !oneOf(held, authTypes) {
		m.file.fail(where, "sc-auth", pytext.Repr(held)+" is not one of "+strings.Join(authTypes, ", "))
	}
}

// oneOf reports whether held is one of the texts listed.
func oneOf(held any, listed []string) bool {
	text, isText := held.(string)
	return isText && slices.Contains(listed, text)
}

func (m *securityManifest) skillGroups() {
	groups := at(m.document, "SkillGroups")
	list, isList := groups.([]any)
	if groups != nil && !isList {
		m.file.fail(value.Path{"SkillGroups"}, "sc-shape", "SkillGroups is a list of groups")
	}
	for number, held := range list {
		where := value.Path{"SkillGroups", number}
		group, isObject := held.(value.Object)
		if !isObject {
			m.file.fail(where, "sc-shape", "a skill group is a map")
			continue
		}
		if format := m.format(at(group, "Format"), where.With("Format")); format != "" {
			m.group(group, format, where)
		}
	}
}

// format is the format a group's Format names, as the reference spells it, or nothing.
func (m *securityManifest) format(held any, where value.Path) string {
	given, _ := held.(string)
	lowered := strings.ToLower(given)
	index := slices.IndexFunc(formats, func(format string) bool { return strings.ToLower(format) == lowered })
	if index < 0 {
		m.file.fail(where, "sc-format", pytext.Repr(held)+" is not one of "+strings.Join(formats, ", "))
		return ""
	}
	format := formats[index]
	if given == format {
		return format
	}
	spelt := formatSpellings[format]
	if spelt == nil {
		spelt = []string{format}
	}
	if slices.Contains(spelt, given) {
		m.file.info(where, "sc-spelling", given+": the reference writes "+format)
	} else {
		m.file.warn(where, "sc-spelling", given+": Microsoft writes "+strings.Join(spelt, " or "))
	}
	return format
}

func (m *securityManifest) group(group value.Object, format string, where value.Path) {
	settings := objectAt(group, "Settings")
	switch format {
	case "MCP":
		m.need(settings, mcpSettings, where.With("Settings"), "an MCP group")
		if at(settings, "UsePluginAuth") == any(false) && !settings.Has("TokenScope") {
			m.file.fail(where.With("Settings"), "sc-settings", "with UsePluginAuth false, needs TokenScope")
		}
		m.openGroups = true
	case "API":
		m.specURL(settings, where.With("Settings"))
		m.openGroups = true
	}
	listed := listAt(group, "Skills")
	if len(listed) == 0 && slices.Contains([]string{"GPT", "KQL", "AGENT"}, format) {
		m.file.fail(where.With("Skills"), "sc-required", "a "+format+" group needs Skills")
	}
	for number, held := range listed {
		path := where.With("Skills").With(number)
		if skill, isObject := held.(value.Object); isObject {
			m.skill(format, settings, skill, path)
		} else {
			m.file.fail(path, "sc-shape", "a skill is a map")
		}
	}
}

func (m *securityManifest) specURL(settings value.Object, where value.Path) {
	switch {
	case settings.Has("OpenApiSpecUrl"):
	case settings.Has("OpenApiSpecURL"):
		m.file.info(where.With("OpenApiSpecURL"), "sc-spelling", "OpenApiSpecURL: the reference writes OpenApiSpecUrl; either is taken")
	default:
		m.file.fail(where, "sc-settings", "an API group needs OpenApiSpecUrl")
	}
}

func (m *securityManifest) skill(format string, group, skill value.Object, where value.Path) {
	name, _ := textAt(skill, "Name")
	_, taken := m.find(name)
	switch {
	case name == "":
		m.file.fail(where.With("Name"), "sc-name", "a skill needs a Name")
	case !isPlainName(name):
		m.file.fail(where.With("Name"), "sc-name", pytext.Repr(name)+" has whitespace or a period")
	case taken:
		m.file.fail(where.With("Name"), "sc-name", "another skill is named "+name+" too")
	}
	if name != "" {
		m.keep(skillEntry{name, where, format, skill})
	}
	if !filled(at(skill, "Description")) {
		m.file.warn(where.With("Description"), "sc-recommended", "has no Description to route on")
	}
	m.inputs(at(skill, "Inputs"), where.With("Inputs"))
	settings := slices.Clone(group)
	for _, pair := range objectAt(skill, "Settings") {
		settings = settings.Set(pair.Key, pair.Value)
	}
	switch format {
	case "AGENT":
		m.agentSkill(skill, settings, where)
	case "KQL", "GPT":
		m.template(format, settings, group.Has("PackageUrl"), where.With("Settings"))
	case "LogicApp":
		m.need(settings, logicAppSettings, where.With("Settings"), "a LogicApp skill")
	}
}

// isPlainName reports whether a skill's or an agent's name has something in it, and neither
// white space nor a period.
func isPlainName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(char rune) bool { return char == '.' || util.PythonSpace(char) })
}

func (m *securityManifest) inputs(inputs any, where value.Path) {
	list, isList := inputs.([]any)
	if inputs != nil && !isList {
		m.file.fail(where, "sc-shape", "Inputs is a list of inputs")
	}
	for number, item := range list {
		if name, _ := textAt(objectOf(item), "Name"); !inputName.MatchString(name) {
			m.file.fail(where.With(number).With("Name"), "sc-name", "an input needs a Name, one word")
		}
	}
}

// inputNames is the names of a skill's inputs.
func inputNames(skill value.Object) []string {
	names := []string{}
	for _, item := range objectsAt(skill, "Inputs") {
		if name, isText := textAt(item, "Name"); isText {
			names = append(names, name)
		}
	}
	return names
}

func (m *securityManifest) agentSkill(skill, settings value.Object, where value.Path) {
	instructions := where.With("Settings").With("Instructions")
	if !filled(at(settings, "Instructions")) {
		m.file.fail(instructions, "sc-settings", "needs Instructions")
	}
	m.length(at(settings, "Instructions"), instructions)
	interfaces := at(skill, "Interfaces")
	list, isList := interfaces.([]any)
	if interfaces == nil {
		m.file.warn(where.With("Interfaces"), "sc-recommended", "has no Interfaces, which the reference marks required for an AGENT skill")
	} else if !isList || slices.ContainsFunc(list, func(item any) bool { return !oneOf(item, skillInterfaces) }) {
		m.file.fail(where.With("Interfaces"), "sc-shape", "Interfaces lists Agent or InteractiveAgent")
	}
}

func (m *securityManifest) template(format string, settings value.Object, packaged bool, where value.Path) {
	sources := []string{}
	for _, key := range templateSources {
		if settings.Has(key) {
			sources = append(sources, key)
		}
	}
	if len(sources) != 1 {
		found := strings.Join(sources, ", ")
		if found == "" {
			found = "none"
		}
		m.file.fail(where, "sc-template", "needs one of Template, TemplateUrl or TemplateFile (found "+found+")")
	}
	if settings.Has("TemplateFile") && !packaged {
		m.file.fail(where, "sc-template", "TemplateFile needs PackageUrl in its group's Settings")
	}
	m.length(at(settings, "Template"), where.With("Template"))
	if format == "GPT" {
		m.model(at(settings, "ModelName"), where.With("ModelName"))
		return
	}
	target := at(settings, "Target")
	if !oneOf(target, kqlTargets) {
		m.file.fail(where.With("Target"), "sc-target", pytext.Repr(target)+" is not one of "+strings.Join(kqlTargets, ", "))
		return
	}
	m.need(settings, targetSettings[target.(string)], where, "a "+target.(string)+" KQL skill")
}

func (m *securityManifest) model(held any, where value.Path) {
	if held == nil {
		m.file.fail(where, "sc-settings", "a GPT skill needs ModelName")
	} else if !oneOf(held, gptModels) {
		m.file.warn(where, "sc-settings", pytext.Repr(held)+": Microsoft's pages name "+strings.Join(gptModels, " and "))
	}
}

func (m *securityManifest) length(held any, where value.Path) {
	text, _ := held.(string)
	if size := utf8.RuneCountInString(text); size > maxTemplate {
		m.file.fail(where, "sc-size", "has "+pytext.Grouped(size)+" characters; the limit is 80,000")
	}
}

func (m *securityManifest) need(settings value.Object, keys []string, where value.Path, what string) {
	missing := []string{}
	for _, key := range keys {
		if !settings.Has(key) {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		m.file.fail(where, "sc-settings", what+" needs "+strings.Join(missing, ", "))
	}
}

func (m *securityManifest) agentDefinitions() {
	where := value.Path{"AgentDefinitions"}
	held := at(m.document, "AgentDefinitions")
	definitions, _ := held.([]any)
	switch {
	case held == nil:
		m.file.info(nil, "sc-shape", "no AgentDefinitions: this uploads as a plugin, not an agent")
	case len(definitions) == 0:
		m.file.fail(where, "sc-shape", "AgentDefinitions is a list of one agent")
	case len(definitions) > 1:
		m.file.fail(where, "sc-shape", "a manifest has one AgentDefinition")
	}
	for number, item := range definitions {
		if definition, isObject := item.(value.Object); isObject {
			m.definition(definition, where.With(number))
		} else {
			m.file.fail(where.With(number), "sc-shape", "an agent definition is a map")
		}
	}
}

func (m *securityManifest) definition(definition value.Object, where value.Path) {
	if name, _ := textAt(definition, "Name"); !isPlainName(name) {
		m.file.fail(where.With("Name"), "sc-name", "needs a Name with no whitespace and no period")
	}
	for _, key := range definitionKeys {
		if !filled(at(definition, key)) {
			m.file.fail(where.With(key), "sc-required", "an agent needs "+key)
		}
	}
	required, isList := at(definition, "RequiredSkillsets").([]any)
	if !isList {
		m.file.fail(where.With("RequiredSkillsets"), "sc-required", "an agent needs RequiredSkillsets")
	} else if m.name != "" && !have(required, m.name) {
		m.file.fail(where.With("RequiredSkillsets"), "sc-skillsets", "does not name "+m.name+", this manifest's own Descriptor.Name")
	}
	if constraint := at(definition, "AgentSingleInstanceConstraint"); constraint != nil && !oneOf(constraint, constraints) {
		m.file.fail(where.With("AgentSingleInstanceConstraint"), "sc-shape",
			pytext.Repr(constraint)+" is not one of "+strings.Join(constraints, ", "))
	}
	m.triggers(listAt(definition, "Triggers"), where.With("Triggers"))
	m.promptSkill(definition, where.With("PromptSkill"))
}

func (m *securityManifest) triggers(triggers []any, where value.Path) {
	if len(triggers) == 0 {
		m.file.fail(where, "sc-required", "an agent needs at least one trigger")
	}
	for number, held := range triggers {
		place := where.With(number)
		trigger, isObject := held.(value.Object)
		if !isObject {
			m.file.fail(place, "sc-shape", "a trigger is a map")
			continue
		}
		if name, _ := textAt(trigger, "Name"); name == "" || strings.ContainsFunc(name, util.PythonSpace) {
			m.file.fail(place.With("Name"), "sc-name", "a trigger needs a Name with no whitespace")
		}
		if !trigger.Has("ProcessSkill") {
			m.file.fail(place.With("ProcessSkill"), "sc-required", "a trigger needs a ProcessSkill")
		}
		for _, key := range []string{"FetchSkill", "ProcessSkill"} {
			if trigger.Has(key) {
				m.resolve(at(trigger, key), place.With(key))
			}
		}
		m.cadence(trigger, place)
	}
}

func (m *securityManifest) cadence(trigger value.Object, where value.Path) {
	if trigger.Has(cadenceKeys[0]) && trigger.Has(cadenceKeys[1]) {
		m.file.warn(where, "sc-cadence", "has both DefaultPeriodSeconds and DefaultPollPeriodSeconds")
	}
	for _, key := range cadenceKeys {
		if !trigger.Has(key) {
			continue
		}
		if seconds, isWhole := value.Big(at(trigger, key)); !isWhole || seconds.Sign() < 0 {
			m.file.fail(where.With(key), "sc-cadence", "is a whole number of seconds, 0 for off")
		} else if key == "DefaultPollPeriodSeconds" {
			m.file.info(where.With(key), "sc-spelling", "DefaultPollPeriodSeconds, as the portal's export writes it; "+
				"the reference writes DefaultPeriodSeconds")
		}
	}
}

// resolve is the skill a Skillset.Skill reference names, when it is this manifest's: a Fail
// when it cannot be, and nothing for a skill of another skillset.
func (m *securityManifest) resolve(held any, where value.Path) (value.Object, bool) {
	reference, _ := held.(string)
	dot := strings.LastIndexByte(reference, '.')
	if dot < 0 {
		m.file.fail(where, "sc-reference", pytext.Repr(held)+" is not Skillset.Skill")
		return nil, false
	}
	skillset, name := reference[:dot], reference[dot+1:]
	if skillset == m.name {
		found, has := m.find(name)
		if !has {
			m.file.fail(where, "sc-reference", m.name+" has no skill "+name)
		}
		return found, has
	}
	if !slices.Contains(m.required, skillset) {
		m.file.fail(where, "sc-reference", skillset+" is neither this manifest's skillset nor in RequiredSkillsets")
	}
	return nil, false
}

func (m *securityManifest) promptSkill(definition value.Object, where value.Path) {
	if !definition.Has("PromptSkill") {
		return
	}
	skill, isOurs := m.resolve(at(definition, "PromptSkill"), where)
	if !isOurs {
		return
	}
	if !have(listAt(skill, "Interfaces"), "InteractiveAgent") {
		m.file.fail(where, "sc-interactive", "the prompt skill's Interfaces needs InteractiveAgent")
	}
	if !slices.Equal(inputNames(skill), []string{interactiveInput}) {
		m.file.fail(where, "sc-interactive", "the prompt skill has one input, named UserRequest")
	}
}

func (m *securityManifest) childSkills() {
	for _, found := range m.skills {
		children := at(found.skill, "ChildSkills")
		if found.format != "AGENT" || children == nil {
			continue
		}
		where := found.where.With("ChildSkills")
		list, isList := children.([]any)
		if !isList {
			m.file.fail(where, "sc-shape", "ChildSkills is a list")
		}
		for number, child := range list {
			m.child(child, where.With(number))
		}
	}
}

func (m *securityManifest) child(held any, where value.Path) {
	child, isText := held.(string)
	if strings.Contains(child, ".") {
		m.resolve(child, where)
		return
	}
	if _, isOurs := m.find(child); !isText || isOurs {
		return
	}
	others := slices.ContainsFunc(m.required, func(name string) bool { return name != m.name })
	if !others && !m.openGroups {
		m.file.fail(where, "sc-reference", child+" is not a skill here, and RequiredSkillsets names no other skillset")
	}
}

func (m *securityManifest) placeholders() {
	for _, found := range m.skills {
		allowed := inputNames(found.skill)
		m.placeholdersIn(objectAt(found.skill, "Settings"), found.where.With("Settings"), allowed)
	}
}

// placeholdersIn checks the placeholders of every text in held, however deep.
func (m *securityManifest) placeholdersIn(held any, where value.Path, allowed []string) {
	switch v := held.(type) {
	case string:
		for _, name := range placeholders(v) {
			if !inputName.MatchString(name) {
				m.file.fail(where, "sc-placeholder", "{{"+name+"}} is not an input's name: render the manifest before checking it")
			} else if !slices.Contains(allowed, name) && !m.settings[name] {
				m.file.fail(where, "sc-placeholder", "{{"+name+"}} is neither an input of this skill nor a Descriptor setting")
			}
		}
	case value.Object:
		for _, pair := range v {
			m.placeholdersIn(pair.Value, where.With(pair.Key), allowed)
		}
	case []any:
		for number, item := range v {
			m.placeholdersIn(item, where.With(number), allowed)
		}
	}
}

// placeholders is the names in a text's {{Name}} placeholders, in order, each once.
func placeholders(text string) []string {
	names := []string{}
	for _, found := range placeholderForm.FindAllStringSubmatch(text, -1) {
		if name := util.PythonStrip(found[1]); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}
