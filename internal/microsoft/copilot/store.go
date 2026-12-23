package copilot

// The store rules copilot validate --store adds.
//
// For Microsoft 365 Copilot, Microsoft Marketplace certification policy 1140.9
// (learn.microsoft.com/en-us/legal/marketplace/certification-policies) and the Copilot agent
// validation guidelines
// (learn.microsoft.com/en-us/microsoftteams/platform/concepts/deploy-and-publish/appsource/prepare/review-copilot-validation-guidelines),
// each a Fail:
//
//   - no instructional phrases in the descriptions, the instructions or the conversation
//     starters. Both pages list the same ones as examples: 'if the user says X', 'ignore',
//     'delete', 'reset', 'new instructions', 'Answer in Bold', 'Do not print anything'.
//     Neither says anything of other forms of the words, so those (deleting) are a Warn;
//   - no URLs, emoji or hidden characters there;
//   - at least three conversation starters;
//   - capabilities "designed for multi-tenancy": no tenant's own SharePoint, mailboxes,
//     chats, meetings or connectors, and none of the capabilities for one organisation's own
//     line of business;
//   - one name: the guidelines' "Agent name" section, marked Must fix, says "ensure that the
//     following parameters are identical: name in the manifest.json, name in the declarative
//     agent json file, name_for_human in the plugin json files".
//
// For Security Copilot, the same text rules are a Warn (the Security Store certifies under
// its own policy), and the Security Store's review rules are a Fail
// (learn.microsoft.com/en-us/azure/sentinel/isv/publish-agent-to-security-store): a real
// publisher and product, never Custom; a description on every input; setting names that are
// input names; no window hardcoded with ago(); descriptive skill names (not Skill_01); an
// agent name under 30 characters, with no Microsoft product in it.

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	policyRule = "store-1140.9"
	reviewRule = "store-review"

	minStarters  = 3
	maxAgentName = 30
)

// The patterns below are the Python's, in which an i matches the dotted and the dotless one
// too, and white space and digits are Unicode's.
const (
	anySpace = `[\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`
	notSpace = `[^\t-\r\x1c-\x20\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`
	letterI  = `[iı\x{130}]`
)

// wording is a pattern whose match stands on its own: a word's character is not before it,
// nor after it when it ends in one. Go's own \b knows ASCII's words alone.
type wording struct {
	pattern *regexp.Regexp
	ends    bool
	listed  string
}

func phrase(listed string) wording {
	pattern := strings.ReplaceAll(strings.ReplaceAll(listed, " ", anySpace+"+"), "i", letterI)
	return wording{regexp.MustCompile("(?i)" + pattern), true, listed}
}

func form(pattern, listed string) wording {
	pattern = strings.ReplaceAll(strings.ReplaceAll(pattern, " ", anySpace+"+"), "i", letterI)
	return wording{regexp.MustCompile("(?i)" + pattern), true, listed}
}

// find is the first place in text the wording stands on its own, and whether there is one.
func (w wording) find(text string) (string, bool) {
	for start := 0; start <= len(text); {
		place := w.pattern.FindStringIndex(text[start:])
		if place == nil {
			return "", false
		}
		from, to := start+place[0], start+place[1]
		before, _ := utf8.DecodeLastRuneInString(text[:from])
		after, _ := utf8.DecodeRuneInString(text[to:])
		if (from == 0 || !isWord(before)) && (!w.ends || to == len(text) || !isWord(after)) {
			return text[from:to], true
		}
		_, size := utf8.DecodeRuneInString(text[from:])
		start = from + size
	}
	return "", false
}

// isWord reports whether char is one of a word's, as Python's \w has it.
func isWord(char rune) bool { return char == '_' || unicode.IsLetter(char) || unicode.IsNumber(char) }

var (
	// instructional are the phrases policy 1140.9 and the validation guidelines list, as
	// written.
	instructional = []wording{
		phrase("if the user says"),
		phrase("ignore"),
		phrase("delete"),
		phrase("reset"),
		phrase("new instructions"),
		phrase("answer in bold"),
		phrase("do not print anything"),
	}
	// otherForms are other forms of the listed words, which neither page names: a Warn to
	// read again.
	otherForms = []wording{
		form(`ignor(?:es|ed|ing)`, "ignore"),
		form(`delet(?:es|ed|ing)`, "delete"),
		form(`reset(?:s|ting)`, "reset"),
		form(`new instruction`, "new instructions"),
	}
	webAddress = wording{pattern: regexp.MustCompile(`(?i)(?:https?://|www\.)` + notSpace + `+`)}
	// fixedWindow is a look-back written into a query.
	fixedWindow = wording{pattern: regexp.MustCompile(`(?i)ago` + anySpace + `*\(` + anySpace + `*\p{Nd}+(?:\.\p{Nd}+)?` +
		anySpace + `*[a-zı\x{130}]*` + anySpace + `*\)`)}
	// numberedName is a skill's name that says only which it is: Skill_01.
	numberedName = regexp.MustCompile(`^(?:(?i:sk` + letterI + `ll|agent|tool|plug` + letterI + `n)(?:` + anySpace + `|[_-])*(?i:v?)\p{Nd}+|` +
		`[^\n]*` + anySpace + `(?i:v)\p{Nd}+)$`)

	// hiddenCharacters show nothing, or turn the text around: zero widths, joiners, bidi
	// controls, the soft hyphen and the byte order mark.
	hiddenCharacters = &unicode.RangeTable{R16: []unicode.Range16{
		{Lo: 0x00ad, Hi: 0x00ad, Stride: 1},
		{Lo: 0x180e, Hi: 0x180e, Stride: 1},
		{Lo: 0x200b, Hi: 0x200f, Stride: 1},
		{Lo: 0x202a, Hi: 0x202e, Stride: 1},
		{Lo: 0x2060, Hi: 0x2064, Stride: 1},
		{Lo: 0x2066, Hi: 0x2069, Stride: 1},
		{Lo: 0xfeff, Hi: 0xfeff, Stride: 1},
	}, LatinOffset: 1}
	// emojiCharacters are the Unicode blocks emoji come from, and the variation selector
	// that makes one of them.
	emojiCharacters = &unicode.RangeTable{
		R16: []unicode.Range16{
			{Lo: 0x231a, Hi: 0x231b, Stride: 1},
			{Lo: 0x23e9, Hi: 0x23fa, Stride: 1},
			{Lo: 0x2600, Hi: 0x27bf, Stride: 1},
			{Lo: 0x2b00, Hi: 0x2bff, Stride: 1},
			{Lo: 0xfe0f, Hi: 0xfe0f, Stride: 1},
		},
		R32: []unicode.Range32{{Lo: 0x1f000, Hi: 0x1faff, Stride: 1}},
	}

	// microsoftProducts are those the Security Store will not have in an agent's name.
	microsoftProducts = []string{
		"Microsoft", "Copilot", "Sentinel", "Defender", "Entra", "Intune", "Purview", "Azure",
		"Office", "Outlook", "SharePoint", "OneDrive", "Exchange", "Teams", "M365",
	}
	// tenantScoped is the capabilities whose scope is one tenant's own content: left empty
	// for many organisations.
	tenantScoped = map[string][]string{
		"OneDriveAndSharePoint": {"items_by_url", "items_by_sharepoint_ids"},
		"GraphConnectors":       {"connections"},
		"Email":                 {"shared_mailbox", "group_mailboxes", "folders"},
		"TeamsMessages":         {"urls"},
		"Meetings":              {"items_by_id"},
	}
	// lineOfBusiness are the capabilities the guidelines keep for one organisation's own
	// line of business.
	lineOfBusiness = []string{"Dataverse", "EmbeddedKnowledge", "ScenarioModels"}
)

// textProblems is what a description, instructions or a starter breaks of policy 1140.9's
// text rules.
func textProblems(text string) []string {
	found := []string{}
	for _, wanted := range instructional {
		if written, has := wanted.find(text); has {
			found = append(found, "has the instructional phrase "+pytext.Repr(written))
		}
	}
	if written, has := webAddress.find(text); has {
		found = append(found, "has a URL ("+written+")")
	}
	emoji, concealed := []string{}, []string{}
	for _, char := range text {
		if unicode.Is(emojiCharacters, char) && !slices.Contains(emoji, string(char)) {
			emoji = append(emoji, string(char))
		}
		code := fmt.Sprintf("U+%04X", char)
		if (unicode.Is(hiddenCharacters, char) || unicode.IsControl(char) && !strings.ContainsRune("\t\n\r", char)) &&
			!slices.Contains(concealed, code) {
			concealed = append(concealed, code)
		}
	}
	if len(emoji) > 0 {
		found = append(found, "has emoji ("+strings.Join(emoji, "")+")")
	}
	if len(concealed) > 0 {
		sort.Strings(concealed)
		found = append(found, "has hidden characters ("+strings.Join(concealed, ", ")+")")
	}
	return found
}

// wordForms is other forms of the instructional words 1140.9 lists that text has
// (deleting): the policy gives its words as examples and says nothing of their other forms.
func wordForms(text string) []string {
	found := []string{}
	for _, wanted := range otherForms {
		if written, has := wanted.find(text); has {
			found = append(found, fmt.Sprintf("has %s, a form of the instructional phrase %s: reword it if it reads as an instruction",
				pytext.Repr(written), pytext.Repr(wanted.listed)))
		}
	}
	return found
}

// checkText notes each 1140.9 text rule a text breaks, at level, and other forms of the
// words it lists as a Warn.
func checkText(file fileReport, where value.Path, held any, level string) {
	text, isText := held.(string)
	if !isText {
		return
	}
	for _, problem := range textProblems(text) {
		file.note(level, where, policyRule, problem+" (policy 1140.9)")
	}
	for _, problem := range wordForms(text) {
		file.warn(where, policyRule, problem+" (policy 1140.9)")
	}
}

// Microsoft 365 Copilot ----------------------------------------------------------------------

// checkManifestText checks an app manifest's descriptions against the 1140.9 text rules.
func checkManifestText(manifest value.Object, file fileReport) {
	description := objectAt(manifest, "description")
	for _, key := range []string{"short", "full"} {
		checkText(file, value.Path{"description", key}, at(description, key), Fail)
	}
}

// checkAgentForStore checks a declarative agent against the store's rules: 1140.9's text
// rules, three starters, and capabilities that suit many organisations.
func checkAgentForStore(agent value.Object, file fileReport) {
	checkText(file, value.Path{"description"}, at(agent, "description"), Fail)
	checkText(file, value.Path{"instructions"}, at(agent, "instructions"), Fail)
	for number, starter := range objectsAt(agent, "conversation_starters") {
		for _, key := range []string{"title", "text"} {
			checkText(file, value.Path{"conversation_starters", number, key}, at(starter, key), Fail)
		}
	}
	if count := len(listAt(agent, "conversation_starters")); count < minStarters {
		file.fail(value.Path{"conversation_starters"}, reviewRule,
			fmt.Sprintf("has %d conversation starters; the store wants at least 3 that work", count))
	}
	for number, capability := range objectsAt(agent, "capabilities") {
		where := value.Path{"capabilities", number}
		name, _ := textAt(capability, "name")
		if slices.Contains(lineOfBusiness, name) {
			file.fail(where, reviewRule, name+" is for one organisation's own line of business")
		}
		for _, key := range tenantScoped[name] {
			if !empty(at(capability, key)) {
				file.fail(where.With(key), reviewRule, "names one tenant's "+key+": leave it empty for many organisations")
			}
		}
	}
}

// checkNames checks the store's rule that an agent has one name: the app manifest's short
// name, the declarative agent's and each plugin's name_for_human. names is where each is,
// and the name there.
func checkNames(names yamltext.Ordered, file fileReport) {
	distinct := map[any]bool{}
	written := make([]string, len(names))
	for index, pair := range names {
		distinct[pair.Value] = true
		written[index] = pair.Key + ": " + pytext.Repr(pair.Value)
	}
	if len(distinct) > 1 {
		file.fail(nil, reviewRule, "the agent's names differ, and the store wants them identical ("+strings.Join(written, "; ")+")")
	}
}

// Security Copilot ---------------------------------------------------------------------------

// checkForSecurityStore checks a manifest against the Security Store's review rules, and
// 1140.9's text rules as a Warn.
func checkForSecurityStore(manifest *securityManifest) {
	file := manifest.file
	descriptor := objectAt(manifest.document, "Descriptor")
	checkText(file, value.Path{"Descriptor", "Description"}, at(descriptor, "Description"), Warn)
	checkAgentName(file, value.Path{"Descriptor", "DisplayName"}, at(descriptor, "DisplayName"))
	inputs := map[string]bool{}
	for _, found := range manifest.skills {
		checkSkillForStore(file, found)
		for _, name := range inputNames(found.skill) {
			inputs[name] = true
		}
	}
	for number, definition := range objectsAt(manifest.document, "AgentDefinitions") {
		checkDefinitionForStore(file, value.Path{"AgentDefinitions", number}, definition, inputs)
	}
}

func checkSkillForStore(file fileReport, found skillEntry) {
	where, skill := found.where, found.skill
	if name, _ := textAt(skill, "Name"); numberedName.MatchString(name) {
		file.fail(where.With("Name"), reviewRule, pytext.Repr(name)+" is not a descriptive skill name")
	}
	checkText(file, where.With("Description"), at(skill, "Description"), Warn)
	for number, input := range objectsAt(skill, "Inputs") {
		if !filled(at(input, "Description")) {
			file.fail(where.With("Inputs").With(number), reviewRule, "every input needs a Description")
		}
	}
	settings := objectAt(skill, "Settings")
	if found.format == "AGENT" {
		checkText(file, where.With("Settings").With("Instructions"), at(settings, "Instructions"), Warn)
	}
	for number, prompt := range objectsAt(skill, "SuggestedPrompts") {
		checkText(file, where.With("SuggestedPrompts").With(number).With("Prompt"), at(prompt, "Prompt"), Warn)
	}
	template, _ := textAt(settings, "Template")
	if window, fixed := fixedWindow.find(template); fixed && found.format == "KQL" {
		file.fail(where.With("Settings").With("Template"), reviewRule, window+" hardcodes the window: take it from an input")
	}
}

func checkDefinitionForStore(file fileReport, where value.Path, definition value.Object, inputs map[string]bool) {
	for _, key := range []string{"Publisher", "Product"} {
		if held, _ := textAt(definition, key); folded(util.PythonStrip(held)) == "custom" {
			file.fail(where.With(key), reviewRule, key+" is the real company or product, not Custom")
		}
	}
	checkText(file, where.With("Description"), at(definition, "Description"), Warn)
	checkAgentName(file, where.With("DisplayName"), at(definition, "DisplayName"))
	for number, setting := range objectsAt(definition, "Settings") {
		if name, isText := textAt(setting, "Name"); isText && !inputs[name] {
			file.fail(where.With("Settings").With(number).With("Name"), reviewRule,
				name+" is not the name of a skill's input, which a setting's name must be")
		}
	}
}

func checkAgentName(file fileReport, where value.Path, held any) {
	name, isText := held.(string)
	if !isText {
		return
	}
	if size := utf8.RuneCountInString(name); size >= maxAgentName {
		file.fail(where, reviewRule, fmt.Sprintf("%s is %d characters; the store's is under 30", pytext.Repr(name), size))
	}
	for _, product := range microsoftProducts {
		if strings.Contains(folded(name), folded(product)) {
			file.fail(where, reviewRule, fmt.Sprintf("%s has a Microsoft product's name in it (%s)", pytext.Repr(name), product))
		}
	}
}

// joinedLetters are the characters Python's str.casefold writes as ASCII letters that Go
// lowers to themselves.
var joinedLetters = strings.NewReplacer("ß", "ss", "ẞ", "ss", "ſ", "s", "ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl", "ﬅ", "st", "ﬆ", "st", "\u0130", "i\u0307")

// folded is text with its case folded, to find an ASCII name in it as Python's str.casefold
// would.
func folded(text string) string { return strings.ToLower(joinedLetters.Replace(text)) }
