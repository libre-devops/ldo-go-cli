package copilot

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// inPackage is what a package that passes, with files in the place of its own, is found to
// break: folder or zipped.
func inPackage(t *testing.T, files copilotfake.Files, levels ...string) []place {
	t.Helper()
	return placesOf(validated(t, false, folderOf(t, "app", copilotfake.Package().With(files))), levels...)
}

// manifestWith is the app manifest with the value at a path another.
func manifestWith(t *testing.T, held any, path ...any) copilotfake.Files {
	t.Helper()
	return copilotfake.Files{"manifest.json": edited(t, copilotfake.Manifest("1.25"), held, path...)}
}

// agentWith is the declarative agent with the value at a path another.
func agentWith(t *testing.T, held any, path ...any) copilotfake.Files {
	t.Helper()
	return copilotfake.Files{"declarativeAgent.json": edited(t, copilotfake.Agent("v1.9"), held, path...)}
}

// but is places without those of a rule: the schema's own, to look at what it leaves out.
func but(places []place, rule string) []place {
	return slices.DeleteFunc(places, func(one place) bool { return one.rule == rule })
}

func TestAPackageThatKeepsTheRules(t *testing.T) {
	want := []place{{Info, "agent-licence", "$.capabilities"}}
	sayPlaces(t, "a folder", inPackage(t, nil), want)
	sayPlaces(t, "a zip", placesOf(validated(t, false, zipOf(t, "app.zip", copilotfake.Package()))), want)
}

func TestTheManifestsVersion(t *testing.T) {
	at := func(level string) []place { return []place{{level, "manifest-version", "$.manifestVersion"}} }
	manifest := copilotfake.Manifest("1.25")
	noAgents := edited(t, manifest, dropped, "copilotAgents")
	for name, tc := range map[string]struct {
		text string
		want []place
	}{
		"1.18 with agents":    {edited(t, manifest, "'1.18'", "manifestVersion"), at(Fail)},
		"1.18 all through":    {copilotfake.Manifest("1.18"), at(Fail)},
		"1.17 without agents": {edited(t, noAgents, "'1.17'", "manifestVersion"), at(Warn)},
		"one to come":         {edited(t, manifest, "'1.40'", "manifestVersion"), at(Warn)},
		"devPreview":          {edited(t, manifest, "devPreview", "manifestVersion"), at(Warn)},
		"none":                {edited(t, manifest, dropped, "manifestVersion"), at(Fail)},
		"another schema URL":  {edited(t, manifest, "https://example.com/v1.19/schema.json", "$schema"), []place{{Warn, "manifest-version", "$['$schema']"}}},
	} {
		sayPlaces(t, name, inPackage(t, copilotfake.Files{"manifest.json": tc.text}, Fail, Warn), tc.want)
	}
	if got := inPackage(t, manifestWith(t, "white", "accentColor")); !slices.Contains(got, place{Fail, "schema", "$.accentColor"}) {
		t.Errorf("the schema: %v", got)
	}
}

func TestWhatTheSchemaLeavesOutOfAManifest(t *testing.T) {
	for version, passes := range map[string]bool{"0.1.0": false, "'1.0'": false, "1.0.0-beta.1": true} {
		found := inPackage(t, manifestWith(t, version, "version"))
		if slices.Contains(found, place{Fail, "app-version", "$.version"}) == passes {
			t.Errorf("the version %s: %v", version, found)
		}
	}
	manifest := edited(t, copilotfake.Manifest("1.25"), "http://example.com/privacy", "developer", "privacyUrl")
	manifest = edited(t, manifest, "Writes hunting queries", "description", "full")
	found := inPackage(t, copilotfake.Files{"manifest.json": manifest})
	for _, want := range []place{{Fail, "app-https", "$.developer.privacyUrl"}, {Warn, "app-description", "$.description"}} {
		if !slices.Contains(found, want) {
			t.Errorf("%v is not in %v", want, found)
		}
	}
}

func TestTheIcons(t *testing.T) {
	for name, tc := range map[string]struct {
		files copilotfake.Files
		want  place
	}{
		"no picture":  {copilotfake.Files{"color.png": "GIF89a"}, place{Fail, "icon", "$.icons.color"}},
		"another":     {copilotfake.Files{"color.png": copilotfake.PNG(96, 96, true)}, place{Fail, "icon", "$.icons.color"}},
		"not clear":   {copilotfake.Files{"outline.png": copilotfake.PNG(32, 32, false)}, place{Warn, "icon", "$.icons.outline"}},
		"not in here": {manifestWith(t, "../color.png", "icons", "color"), place{Fail, "missing-file", "$.icons.color"}},
	} {
		sayPlaces(t, name, inPackage(t, tc.files, Fail, Warn), []place{tc.want})
	}
	gone := folderOf(t, "app", copilotfake.Package().Without("color.png"))
	sayPlaces(t, "missing", placesOf(validated(t, false, gone), Fail, Warn), []place{{Fail, "missing-file", "$.icons.color"}})
}

func TestAPNGsHeader(t *testing.T) {
	solid := copilotfake.PNG(32, 32, false)
	at := strings.Index(solid, "IDAT") - 4
	cleared := solid[:at] + "\x00\x00\x00\x06tRNS" + strings.Repeat("\x00", 10) + solid[at:]
	for name, tc := range map[string]struct {
		data          string
		width, height uint32
		clear, read   bool
	}{
		"clear": {copilotfake.PNG(192, 192, true), 192, 192, true, true}, "solid": {solid, 32, 32, false, true},
		"cleared by a tRNS": {cleared, 32, 32, true, true}, "cut short": {data: "\x89PNG\r\n\x1a\n"},
	} {
		width, height, clear, read := pngHeader([]byte(tc.data))
		if width != tc.width || height != tc.height || clear != tc.clear || read != tc.read {
			t.Errorf("%s: %d by %d, clear %t, read %t", name, width, height, clear, read)
		}
	}
}

func TestTheDeclarativeAgentMustBeThereAndReadable(t *testing.T) {
	gone := folderOf(t, "app", copilotfake.Package().Without("declarativeAgent.json"))
	sayPlaces(t, "gone", placesOf(validated(t, false, gone)), []place{{Fail, "missing-file", "$.copilotAgents.declarativeAgents[0].file"}})
	for name, text := range map[string]string{"broken": "{", "a list": "[]", "null": "null", "a value": "1"} {
		sayPlaces(t, name, inPackage(t, copilotfake.Files{"declarativeAgent.json": text}), []place{{Fail, "parse", ""}})
		sayPlaces(t, "a manifest: "+name, inPackage(t, copilotfake.Files{"manifest.json": text}), []place{{Fail, "parse", ""}})
	}
}

func TestJSONThatIsNoObjectOrIsNestedTooDeepFails(t *testing.T) {
	plugged := copilotfake.Package().With(agentWith(t, "[{id: hunts, file: plugin.json}]", "actions")).With(copilotfake.Files{"plugin.json": copilotfake.Plugin, "openapi.yaml": "openapi: 3.0.0\n"})
	deep := strings.Repeat("[", 100_000)
	for text, want := range map[string]string{"[]": "it does not hold a JSON object", "null": "it does not hold a JSON object",
		deep: "it is not JSON: Nested more than ", `{"version": ` + deep: "it is not JSON: Nested more than "} {
		for _, name := range []string{"manifest.json", "declarativeAgent.json", "plugin.json"} {
			path := folderOf(t, "app", plugged.With(copilotfake.Files{name: text}))
			failed := []Finding{}
			for _, one := range validated(t, false, path) {
				if one.Level == Fail {
					failed = append(failed, one)
				}
			}
			if len(failed) != 1 || failed[0].Rule != "parse" || failed[0].File != filepath.Join(path, name) || !strings.HasPrefix(failed[0].Message, want) {
				t.Errorf("%.20s in %s: %+v", text, name, failed)
			}
		}
	}
	for _, text := range []string{deep, `{"id": ` + deep} {
		path := zipOf(t, "app.zip", copilotfake.Files{"manifest.json": text})
		if _, err := ReadPackage(path); err == nil || !strings.HasPrefix(err.Error(), path+": manifest.json is not JSON: Nested more than ") {
			t.Errorf("to publish: %v", err)
		}
	}
}

func TestAnAddressThatCannotBeReadIsAFinding(t *testing.T) {
	const bad = "https://[bad"
	files := agentWith(t, "[x, {name: WebSearch, sites: [x, {url: 'https://[bad'}, {url: 'https://[::1]:80/a'}, {url: 'https://1]/a/b/c?d'}]}]", "capabilities")
	found := []Finding{}
	for _, one := range validated(t, false, folderOf(t, "app", copilotfake.Package().With(files))) {
		if one.Rule == "agent-web-search" {
			found = append(found, one)
		}
	}
	sayPlaces(t, "sites", placesOf(found), []place{{Fail, "agent-web-search", "$.capabilities[1].sites[1].url"}, {Fail, "agent-web-search", "$.capabilities[1].sites[3].url"}})
	for _, one := range found {
		if one.Message != "is not an address that can be read" {
			t.Errorf("said %q", one.Message)
		}
	}

	manifest := copilotfake.Manifest("1.25")
	sayPlaces(t, "an icon", but(inPackage(t, copilotfake.Files{"manifest.json": edited(t, manifest, bad, "icons", "color")}, Fail), "schema"),
		[]place{{Fail, "missing-file", "$.icons.color"}})
	sayPlaces(t, "an agent", but(inPackage(t, copilotfake.Files{"manifest.json": edited(t, manifest, bad, "copilotAgents", "declarativeAgents", 0, "file")}, Fail), "schema"),
		[]place{{Fail, "missing-file", "$.copilotAgents.declarativeAgents[0].file"}})
	sayPlaces(t, "a plugin", but(inPackage(t, agentWith(t, "[{id: a, file: 'https://[bad'}]", "actions"), Fail), "schema"),
		[]place{{Fail, "missing-file", "$.actions[0].file"}})
	sayPlaces(t, "a skill", but(inPackage(t, agentWith(t, "[{folder: 'https://[bad'}]", "agent_skills"), Fail), "schema"),
		[]place{{Fail, "skill-folder", "$.agent_skills[0].folder"}})
	// A plugin may name an address for its description, but not one that cannot be read.
	files = agentWith(t, "[{id: hunts, file: plugin.json}]", "actions")
	for address, want := range map[string][]place{bad: {{Fail, "missing-file", "$.runtimes[0].spec.url"}}, "https://good.example/a.yaml": nil} {
		files["plugin.json"] = edited(t, copilotfake.Plugin, address, "runtimes", 0, "spec", "url")
		sayPlaces(t, address, but(inPackage(t, files, Fail), "schema"), want)
	}
}

func TestTheAgentIsCheckedAgainstTheSchemaOfItsVersion(t *testing.T) {
	for version, want := range map[string][]place{
		"v1.5": {{Warn, "schema-version", "$.version"}}, "'1.9'": nil, "latest": {{Fail, "schema-version", "$.version"}},
	} {
		sayPlaces(t, version, but(inPackage(t, agentWith(t, version, "version"), Fail, Warn), "schema"), want)
	}
	agent := edited(t, edited(t, copilotfake.Agent("v1.9"), dropped, "instructions"), dropped, "conversation_starters")
	sayPlaces(t, "bare", inPackage(t, copilotfake.Files{"declarativeAgent.json": agent}, Warn),
		[]place{{Warn, "agent-instructions", "$.instructions"}, {Warn, "agent-starters", "$.conversation_starters"}})
}

func TestCapabilitiesAndWhatAUserNeeds(t *testing.T) {
	agent := agentWith(t, `
- name: WebSearch
  sites: [{url: https://learn.microsoft.com/a/b/c}, {url: 'https://x.com/?q=1'}, x]
- {name: EmbeddedKnowledge, files: [{file: k.txt}]}
- {name: Email}
- x
`, "capabilities")
	sayPlaces(t, "capabilities", but(inPackage(t, agent), "schema"), []place{
		{Warn, "agent-capability", "$.capabilities[1]"}, {Fail, "agent-web-search", "$.capabilities[0].sites[0].url"},
		{Fail, "agent-web-search", "$.capabilities[0].sites[1].url"}, {Info, "agent-licence", "$.capabilities"},
	})
	// What is not a map is still counted: the path is that of the item in the file.
	agent = agentWith(t, "[x, {name: EmbeddedKnowledge, files: [{file: k.txt}]}]", "capabilities")
	sayPlaces(t, "after what is no map", but(inPackage(t, agent, Warn), "schema"), []place{{Warn, "agent-capability", "$.capabilities[1]"}})
	found := validated(t, false, folderOf(t, "app", copilotfake.Package().With(agentWith(t, "[{name: OneDriveAndSharePoint}, {name: People}]", "capabilities"))))
	if len(found) != 1 || found[0].Message != "a user needs: licence, because of People" {
		t.Errorf("found %+v", found)
	}
}

func TestAPluginAndTheFilesItNames(t *testing.T) {
	plugin := edited(t, copilotfake.Plugin, "{type: RemoteMCPServer, spec: {url: 'https://x', mcp_tool_description: {file: tools.json}}}", "runtimes", 1)
	plugin = edited(t, plugin, "x", "runtimes", 2)
	plugin = edited(t, plugin, "{response_semantics: {static_template: {file: card.json}}}", "functions", 0, "capabilities")
	files := agentWith(t, "[{id: hunts, file: plugin.json}, {id: gone, file: gone.json}, x]", "actions")
	files = files.With(copilotfake.Files{"plugin.json": plugin, "openapi.yaml": "openapi: 3.0.0\n", "tools.json": "{}"})
	sayPlaces(t, "a plugin", but(inPackage(t, files, Fail, Warn), "schema"), []place{
		{Fail, "missing-file", "$.functions[0].capabilities.response_semantics.static_template.file"}, {Fail, "missing-file", "$.actions[1].file"},
	})
	files = agentWith(t, "[{id: hunts, file: plugin.json}]", "actions").With(copilotfake.Files{"plugin.json": "["})
	sayPlaces(t, "a broken one", inPackage(t, files, Fail, Warn), []place{{Fail, "parse", ""}})
}

func TestAnAgentsSkills(t *testing.T) {
	files := agentWith(t, `[{folder: skills/write-hunts}, {folder: 'skills\other'}, {folder: ../outside}, {folder: skills/missing}, x]`, "agent_skills")
	files = files.With(copilotfake.Files{"skills/write-hunts/SKILL.md": copilotfake.Skill, "skills/write-hunts/references/kql.md": "notes"})
	sayPlaces(t, "skills", but(inPackage(t, files, Fail, Warn), "schema"), []place{
		{Fail, "skill-folder", "$.agent_skills[1].folder"}, {Fail, "skill-folder", "$.agent_skills[2].folder"}, {Fail, "skill-folder", "$.agent_skills[3].folder"},
	})
}

func TestSkillsAManifestCarriesAndOtherFilesItNames(t *testing.T) {
	manifest := edited(t, copilotfake.Manifest("1.25"), "[{folder: skills/write-hunts}, x]", "agentSkills")
	manifest = edited(t, manifest, "[{toolSource: {remoteMcpServer: {mcpToolDescription: {file: tools.json}}}}, x]", "agentConnectors")
	manifest = edited(t, manifest, "{defaultLanguageTag: en-gb, defaultLanguageFile: en-gb.json, additionalLanguages: [{languageTag: fr, file: fr.json}, x]}", "localizationInfo")
	path := zipOf(t, "app.zip", copilotfake.Package().With(copilotfake.Files{
		"manifest.json": manifest, "skills/write-hunts/SKILL.md": copilotfake.Skill, "tools.json": "{}", "en-gb.json": "{}",
	}))
	sayPlaces(t, "files", but(placesOf(validated(t, false, path), Fail, Warn), "schema"), []place{{Fail, "missing-file", ""}})
}

func TestAZipHoldsWhatItsManifestsNameAndNoHiddenFiles(t *testing.T) {
	files := copilotfake.Package().With(copilotfake.Files{".DS_Store": "x", "notes.md": "x"})
	path := zipOf(t, "app.zip", files)
	sayPlaces(t, "a zip", placesOf(validated(t, false, path), Fail, Warn), []place{{Fail, "package-layout", ""}, {Warn, "package-layout", ""}})
	inFolder := inPackage(t, files, Info)
	if inFolder[len(inFolder)-1] != (place{Info, "package-layout", ""}) {
		t.Errorf("a folder: %v", inFolder)
	}
	lowered(t, &maxPackage, 10)
	if found := placesOf(validated(t, false, path)); !slices.Contains(found, place{Warn, "package-size", ""}) {
		t.Errorf("too big: %v", found)
	}
}

func TestTheStoreWantsTheAgentsNamesToMatch(t *testing.T) {
	files := agentWith(t, "[{id: hunts, file: plugin.json}]", "actions")
	files = files.With(copilotfake.Files{"plugin.json": edited(t, copilotfake.Plugin, "Hunts", "name_for_human"), "openapi.yaml": "openapi: 3.0.0\n"})
	said := []string{}
	for _, one := range validated(t, true, folderOf(t, "app", copilotfake.Package().With(files))) {
		if one.Rule == "store-review" {
			said = append(said, one.Message)
		}
	}
	want := []string{"the agent's names differ, and the store wants them identical (manifest.json name.short: 'Hunt Author'; " +
		"declarativeAgent.json name: 'Hunt Author'; plugin.json name_for_human: 'Hunts')"}
	if !reflect.DeepEqual(said, want) {
		t.Errorf("said %q", said)
	}
}
