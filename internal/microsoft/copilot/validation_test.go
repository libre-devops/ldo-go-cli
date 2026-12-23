package copilot

import (
	"path/filepath"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

func storePackageFiles() copilotfake.Files {
	return copilotfake.Files{"PackageManifest.yaml": copilotfake.StoreManifest, "TriageAgent/AgentManifest.yaml": copilotfake.SecurityCopilot}
}

func TestASecurityStorePackagesLayout(t *testing.T) {
	files := storePackageFiles()
	for _, store := range []bool{false, true} {
		sayPlaces(t, "one that passes", placesOf(validated(t, store, zipOf(t, "store.zip", files))), nil)
	}
	layout := []place{{Fail, "store-package", ""}}
	for name, tc := range map[string]struct {
		files copilotfake.Files
		want  []place
	}{
		"broken":  {files.With(copilotfake.Files{"PackageManifest.yaml": "manifest: [\n"}), []place{{Fail, "parse", ""}}},
		"a list":  {files.With(copilotfake.Files{"PackageManifest.yaml": "- a\n"}), layout},
		"nothing": {files.With(copilotfake.Files{"PackageManifest.yaml": "null\n"}), layout},
		"empty":   {files.With(copilotfake.Files{"PackageManifest.yaml": "manifest: []\nschema:\n  version: '2.0'\n"}), []place{{Fail, "store-package", "$.manifest"}, {Fail, "store-package", "$.schema.version"}}},
		"odd entries": {files.With(copilotfake.Files{"PackageManifest.yaml": "manifest:\n  - x\n  - id: a\n    type: Plugin\nschema:\n  version: '1.0.0'\n"}),
			[]place{{Fail, "store-package", "$.manifest[0]"}, {Fail, "store-package", "$.manifest[1].description"}, {Fail, "store-package", "$.manifest[1].type"}}},
		"no agent":       {files.Without("TriageAgent/AgentManifest.yaml"), layout},
		"a hidden file":  {files.With(copilotfake.Files{"__MACOSX/._AgentManifest.yaml": "x"}), layout},
		"a broken agent": {files.With(copilotfake.Files{"TriageAgent/AgentManifest.yaml": "Descriptor: [\n"}), []place{{Fail, "parse", ""}}},
	} {
		sayPlaces(t, name, placesOf(validated(t, false, zipOf(t, "store.zip", tc.files))), tc.want)
	}
}

func TestAStorePackageCarriesItsOpenAPIDescription(t *testing.T) {
	for name, tc := range map[string]struct {
		key, spec string
		carried   bool
		want      []place
	}{
		"carried": {"OpenApiSpecUrl", "openapispec_1.yaml", true, nil},
		"gone":    {"OpenApiSpecUrl", "openapispec_1.yaml", false, []place{{Fail, "store-package", "$.SkillGroups[2].Settings.OpenApiSpecUrl"}}},
		"away": {"OpenApiSpecURL", "https://example.com/openapi.yaml", false,
			[]place{{Info, "sc-spelling", "$.SkillGroups[2].Settings.OpenApiSpecURL"}, {Warn, "store-package", "$.SkillGroups[2].Settings.OpenApiSpecURL"}}},
	} {
		agent := securityManifestWith(t, set("{Format: API, Settings: {"+tc.key+": '"+tc.spec+"'}, Skills: [{Name: Lookup, Description: x}]}", nil, "SkillGroups", 2),
			set("x", nil, "SkillGroups", 3), set("{Format: API}", nil, "SkillGroups", 4))
		files := storePackageFiles().With(copilotfake.Files{"TriageAgent/AgentManifest.yaml": agent})
		if tc.carried {
			files["TriageAgent/openapispec_1.yaml"] = "openapi: 3.0.0\n"
		}
		found := placesOf(validated(t, false, zipOf(t, "store.zip", files)))
		sayPlaces(t, name, but(but(found, "sc-settings"), "sc-shape"), tc.want)
	}
}

func TestAFileOnItsOwnIsCheckedAgainstItsSchema(t *testing.T) {
	folder := folderOf(t, "files", copilotfake.Files{
		"declarativeAgent.json": copilotfake.Agent("v1.9"), "plugin.json": copilotfake.Plugin, "manifest.dev.json": copilotfake.Manifest("1.25"),
		"old.json": edited(t, copilotfake.Agent("v1.9"), "v1.2", "version"),
	})
	alone := place{Info, "single-file", ""}
	for name, want := range map[string][]place{
		"declarativeAgent.json": {alone}, "plugin.json": {alone}, "manifest.dev.json": {alone}, "old.json": {{Warn, "schema-version", "$.version"}, alone},
	} {
		sayPlaces(t, name, but(placesOf(validated(t, false, filepath.Join(folder, name))), "schema"), want)
	}
}

func TestWhatIsNoneOfTheThingsChecked(t *testing.T) {
	folder := folderOf(t, "files", copilotfake.Files{"notes.txt": "x", "broken.json": "{", "list.json": "[]"})
	copilotfake.Files{"app/manifest.json": "{}"}.Zip(t, filepath.Join(folder, "nested.zip"))
	copilotfake.Files{"readme.md": "x"}.Zip(t, filepath.Join(folder, "other.zip"))
	for name, rule := range map[string]string{"notes.txt": "unknown", "broken.json": "parse", "list.json": "unknown", "nested.zip": "package-layout", "other.zip": "unknown"} {
		sayPlaces(t, name, placesOf(validated(t, false, filepath.Join(folder, name))), []place{{Fail, rule, ""}})
	}
}
