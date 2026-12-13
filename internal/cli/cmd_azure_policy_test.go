package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/policyfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/policy"
)

const (
	policyGroup  = "/subscriptions/" + testSubscription + "/resourceGroups/rg-app"
	publicBlobs  = policyfake.Storage + "/allowBlobPublicAccess"
	policyEffect = `{"type": "String", "allowedValues": ["Audit", "Deny"], "defaultValue": "Audit"}`
)

// providerRoutes answer the providers API for Microsoft.Storage.
func providerRoutes() httpfake.Handler {
	return httpfake.Routes(httpfake.Route{Match: "GET /providers/Microsoft.Storage", Reply: httpfake.JSON(policyfake.StorageProvider())})
}

// policyRule is a rule on storage accounts: the type, then condition, with then's effect
// and more of then.
func policyRule(condition, effect, then string) string {
	if then != "" {
		then = ", " + then
	}
	return `{"if": {"allOf": [{"field": "type", "equals": "` + policyfake.Storage + `"}, ` + condition + `]}, ` +
		`"then": {"effect": "` + effect + `"` + then + `}}`
}

// publicBlobsDefinition is a definition with an effect parameter that acts on storage
// accounts open to public blobs.
var publicBlobsDefinition = `{"properties": {"mode": "All", "parameters": {"effect": ` + policyEffect + `}, "policyRule": ` +
	policyRule(`{"field": "`+publicBlobs+`", "equals": true}`, "[parameters('effect')]", "") + `}}`

// storageAccount is a storage account with properties (JSON text).
func storageAccount(name, properties string) string {
	return `{"type": "` + policyfake.Storage + `", "name": "` + name + `", "id": "` + policyGroup + `/providers/` +
		policyfake.Storage + `/` + name + `", "location": "uksouth", "properties": ` + properties + `}`
}

// writeText is text in the file path, made with its folder.
func writeText(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeAliases saves the catalogue the shared cases read to path.
func writeAliases(t *testing.T, path string) string {
	t.Helper()
	written, _ := sharedcases.File(t, "policy-eval").Get("aliases")
	catalogue, err := policy.CatalogueFromJSON(written, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.WriteCatalogue(path, catalogue); err != nil {
		t.Fatal(err)
	}
	return path
}

// policyFiles are the definition, a file of resources, and the aliases, in a new folder.
func policyFiles(t *testing.T, resources string) (string, string, string) {
	t.Helper()
	folder := t.TempDir()
	return writeText(t, filepath.Join(folder, "no-public-blobs.json"), publicBlobsDefinition),
		writeText(t, filepath.Join(folder, "resources.json"), resources),
		writeAliases(t, filepath.Join(folder, "aliases.json"))
}

func TestPolicyAliasesListsEachAliasWithItsPath(t *testing.T) {
	h := newHarness(t, providerRoutes())
	var records []map[string]any
	if err := json.Unmarshal([]byte(h.ok("azure", "policy", "aliases", policyfake.Storage, "-o", "json")), &records); err != nil {
		t.Fatal(err)
	}
	first := records[0]
	if first["resource_type"] != policyfake.Storage || first["alias"] != policyfake.TLS ||
		first["path"] != "properties.minimumTlsVersion" || first["modifiable"] != true || len(records) != 3 {
		t.Errorf("%v", records)
	}
	contains(t, h.ok("azure", "policy", "aliases", policyfake.Storage), "TYPE", "MODIFIABLE", "yes", "sku.name")
}

func TestPolicyAliasesSavesToAFileAndKeepsItsOtherTypes(t *testing.T) {
	h := newHarness(t, providerRoutes())
	path := writeAliases(t, filepath.Join(t.TempDir(), "aliases.json"))
	if out := h.ok("azure", "policy", "aliases", "Microsoft.Storage", "--save", path); out != "" {
		t.Errorf("stdout: %s", out)
	}
	contains(t, h.err.String(), "saved 2 resource type(s) and 3 alias(es) to "+path)
	saved, err := policy.ReadCatalogue(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ResourceType("Microsoft.Network/networkSecurityGroups") == nil {
		t.Error("the other types are kept")
	}
	if _, ok := saved.Alias(policyfake.Storage + "/sku.name"); !ok {
		t.Error("the new alias is saved")
	}
}

func TestPolicyAliasesSavesANewFile(t *testing.T) {
	h := newHarness(t, providerRoutes())
	path := filepath.Join(t.TempDir(), "new.json")
	h.ok("azure", "policy", "aliases", policyfake.Storage, "--save", path)
	if saved, err := policy.ReadCatalogue(path); err != nil || saved.Len() != 1 {
		t.Errorf("%v %v", saved, err)
	}
}

func TestPolicyAliasesRefusesWhatItCannotUse(t *testing.T) {
	h := newHarness(t, providerRoutes())
	contains(t, h.fails(1, "azure", "policy", "aliases", "storage"), "is not a resource type or a provider namespace")
	contains(t, usageError(h.fails(2, "azure", "policy", "aliases", policyfake.Storage, "--save", t.TempDir())), "is a directory")
	broken := writeText(t, filepath.Join(t.TempDir(), "aliases.json"), "[]")
	contains(t, h.fails(1, "azure", "policy", "aliases", policyfake.Storage, "--save", broken), "is not a file of aliases")
	contains(t, h.fails(1, "azure", "policy", "aliases", policyfake.Storage, "-p", "nope"), "nope")
}

func TestPolicyEvalExits3WhenTheDefinitionWouldAct(t *testing.T) {
	definition, resources, known := policyFiles(t, storageAccount("stapp", `{"allowBlobPublicAccess": true}`))
	h := newHarness(t, nil)
	h.fails(3, "azure", "policy", "eval", definition, resources, "--aliases", known, "--param", "effect=Deny")
	contains(t, h.out.String(), "Deny", "the if is true, so Azure applies Deny")
}

func TestPolicyEvalOfResourcesFromStdinThatComplyExits0(t *testing.T) {
	definition, _, known := policyFiles(t, "[]")
	h := newHarness(t, nil)
	h.stdin = `{"value": [` + storageAccount("stapp", `{"allowBlobPublicAccess": false}`) + `, ` + storageAccount("other", "{}") + `]}`
	var records []map[string]any
	if err := json.Unmarshal([]byte(h.ok("azure", "policy", "eval", definition, "-", "--aliases", known, "-o", "json")), &records); err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0]["outcome"] != "compliant" || records[1]["outcome"] != "compliant" {
		t.Errorf("%v", records)
	}
}

func TestPolicyEvalExplainsEachConditionAndTheResourceAsItWouldBe(t *testing.T) {
	_, resources, known := policyFiles(t, storageAccount("stapp", `{"minimumTlsVersion": "TLS1_0"}`))
	modify := `{"mode": "All", "policyRule": ` + policyRule(`{"field": "`+policyfake.TLS+`", "notEquals": "TLS1_2"}`, "modify",
		`"details": {"operations": [{"operation": "addOrReplace", "field": "`+policyfake.TLS+`", "value": "TLS1_2"}]}`) + `}`
	definition := writeText(t, filepath.Join(t.TempDir(), "tls.yaml"), modify)
	h := newHarness(t, nil)
	h.fails(3, "azure", "policy", "eval", definition, resources, "--aliases", known, "--explain")
	contains(t, h.out.String(), "if.allOf[1]", "field "+policyfake.TLS+" notEquals TLS1_2", "The resource as it would be:",
		`"minimumTlsVersion": "TLS1_2"`, "STEP", "RESULT")
}

func TestPolicyEvalTakesParametersFromAFileAndRelatedResources(t *testing.T) {
	definition, resources, known := policyFiles(t, storageAccount("stapp", `{"allowBlobPublicAccess": true}`))
	folder := t.TempDir()
	params := writeText(t, filepath.Join(folder, "params.json"), `{"parameters": {"effect": {"value": "Deny"}}}`)
	related := writeText(t, filepath.Join(folder, "related.yaml"), "- {type: Microsoft.KeyVault/vaults, name: kv}\n")
	h := newHarness(t, nil)
	h.fails(3, "azure", "policy", "eval", definition, resources, "--params", params, "--related", related, "--aliases", known,
		"--now", "2026-12-01T10:00:00Z", "-o", "json")
	var records []map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &records); err != nil {
		t.Fatal(err)
	}
	if records[0]["effect"] != "Deny" {
		t.Errorf("%v", records)
	}
}

func TestPolicyEvalRefusesWhatItCannotRead(t *testing.T) {
	definition, resources, _ := policyFiles(t, storageAccount("stapp", "{}"))
	h := newHarness(t, nil)
	base := []string{"azure", "policy", "eval", definition}
	contains(t, h.fails(1, append(base, resources, "--param", "effect")...), "--param takes NAME=VALUE")
	contains(t, h.fails(1, append(base, resources, "--param", "nope=1")...), "has no parameter nope")
	contains(t, h.fails(1, append(base, resources, "--now", "soon")...), "--now takes a date and time")
	empty := writeText(t, filepath.Join(t.TempDir(), "empty.json"), "[]")
	contains(t, h.fails(1, append(base, empty)...), "holds no resources")
	h.stdin = "[1]"
	contains(t, h.fails(1, append(base, "-")...), "stdin resource 1 is not a JSON object")
	missing := filepath.Join(t.TempDir(), "missing.json")
	contains(t, h.fails(1, append(base, missing)...), "cannot read")
	contains(t, h.fails(1, append(base, resources, "--params", missing)...), "cannot read")
	contains(t, h.fails(1, append(base, resources, "--related", missing)...), "cannot read")
	contains(t, h.fails(1, append(base, resources, "--aliases", missing)...), "cannot read")
	contains(t, usageError(h.fails(2, append(base, resources, "--related", t.TempDir())...)), "is a directory")
	contains(t, usageError(h.fails(2, "azure", "policy", "eval", t.TempDir(), resources)), "is a directory")
}

func TestPolicyEvalNeedsItsArguments(t *testing.T) {
	h := newHarness(t, nil)
	contains(t, usageError(h.fails(2, "azure", "policy", "eval")), "accepts 2 arg(s), received 0")
}

const policyTests = `cases:
  - name: Public blobs
    resource:
      type: Microsoft.Storage/storageAccounts
      name: st
      properties: {allowBlobPublicAccess: true}
    expect: Audit
  - name: Private blobs
    resource:
      type: Microsoft.Storage/storageAccounts
      name: st
      properties: {allowBlobPublicAccess: false}
    expect: EXPECTED
`

// policySuite is a definitions folder and a tests folder with the aliases in it.
func policySuite(t *testing.T, expected string) (string, string) {
	t.Helper()
	folder := t.TempDir()
	definitions, tests := filepath.Join(folder, "definitions"), filepath.Join(folder, "tests")
	writeText(t, filepath.Join(definitions, "no-public-blobs.json"), publicBlobsDefinition)
	writeText(t, filepath.Join(tests, "no-public-blobs.yaml"), strings.Replace(policyTests, "EXPECTED", expected, 1))
	writeAliases(t, filepath.Join(tests, "aliases.json"))
	return definitions, tests
}

func TestPolicyTestRunsEveryCaseWithTheAliasesBesideTheTests(t *testing.T) {
	definitions, tests := policySuite(t, "compliant")
	h := newHarness(t, nil)
	contains(t, h.ok("azure", "policy", "test", definitions, "--tests", tests), "Public blobs", "pass")
	contains(t, h.err.String(), "1 definition(s): 2 passed, 0 failed")
}

func TestPolicyTestExits3OnAFailedCaseAndGivesItsTraceInJSON(t *testing.T) {
	definitions, tests := policySuite(t, "Deny")
	h := newHarness(t, nil)
	h.fails(3, "azure", "policy", "test", definitions, "--tests", tests, "-o", "json")
	var records []map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &records); err != nil {
		t.Fatal(err)
	}
	failed := records[1]
	trace, _ := failed["trace"].([]any)
	if failed["passed"] != false || failed["outcome"] != "compliant" || len(trace) == 0 ||
		trace[0].(map[string]any)["path"] != "if.allOf[0]" {
		t.Errorf("%v", failed)
	}
	if passed, _ := records[0]["trace"].([]any); len(passed) != 0 {
		t.Error("a case that passed has no trace")
	}
	h.fails(3, "azure", "policy", "test", definitions, "--tests", tests)
	contains(t, h.out.String(), "fail", "the if is false")
}

func TestPolicyTestRunsOnlyTheCaseNamedWithAliasesGiven(t *testing.T) {
	definitions, tests := policySuite(t, "compliant")
	known := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.Rename(filepath.Join(tests, "aliases.json"), known); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	out := h.ok("azure", "policy", "test", definitions, "--tests", tests, "--case", "Public blobs", "--aliases", known,
		"--now", "2026-12-01T10:00:00Z")
	if strings.Contains(out, "Private blobs") {
		t.Errorf("%s", out)
	}
}

func TestPolicyTestRefusesWhatItCannotUse(t *testing.T) {
	definitions, tests := policySuite(t, "compliant")
	h := newHarness(t, nil)
	file := filepath.Join(tests, "no-public-blobs.yaml")
	contains(t, usageError(h.fails(2, "azure", "policy", "test", definitions, "--tests", file)), "is a file")
	contains(t, usageError(h.fails(2, "azure", "policy", "test", definitions, "--tests", tests, "--aliases", tests)), "is a directory")
	contains(t, h.fails(1, "azure", "policy", "test", filepath.Join(t.TempDir(), "missing"), "--tests", tests),
		"is neither a file nor a folder")
	contains(t, h.fails(1, "azure", "policy", "test", definitions, "--tests", filepath.Join(t.TempDir(), "missing")),
		"is not a folder of test files")
	contains(t, h.fails(1, "azure", "policy", "test", definitions, "--tests", tests, "--now", "soon"), "--now takes a date and time")
	writeText(t, filepath.Join(tests, "aliases.json"), "{}")
	contains(t, h.fails(1, "azure", "policy", "test", definitions, "--tests", tests), "is not a file of aliases")
}

// raiseTLS is a definition that raises a storage account's TLS version with Modify.
var raiseTLS = `{"mode": "All", "policyRule": ` + policyRule(`{"field": "`+policyfake.TLS+`", "notEquals": "TLS1_2"}`, "modify",
	`"details": {"operations": [{"operation": "addOrReplace", "field": "`+policyfake.TLS+`", "value": "TLS1_2"}]}`) + `}`

// raiseTLSTests are tests of raiseTLS with a pass, a failure and a case that cannot be
// read, so every key of test's JSON is filled and null.
const raiseTLSTests = `cases:
  - name: An old TLS version is raised
    resource: RESOURCE
    expect: Modify
  - name: Expected wrongly, so it fails
    resource: RESOURCE
    expect: compliant
  - name: Not readable
    expect: maybe
`

// policyEvalFiles are the arguments eval's recorded JSON is made with: a definition that
// modifies a resource, explained.
func policyEvalFiles(t *testing.T, _ *harness) []string {
	folder := t.TempDir()
	return []string{writeText(t, filepath.Join(folder, "raise-tls.json"), raiseTLS),
		writeText(t, filepath.Join(folder, "storage.json"), storageAccount("stapp", `{"minimumTlsVersion": "TLS1_0"}`)),
		"--aliases", writeAliases(t, filepath.Join(folder, "aliases.json")), "--explain"}
}

// policyTestSuite are the arguments test's recorded JSON is made with.
func policyTestSuite(t *testing.T, _ *harness) []string {
	folder := t.TempDir()
	definitions, tests := filepath.Join(folder, "definitions"), filepath.Join(folder, "tests")
	writeText(t, filepath.Join(definitions, "raise-tls.json"), raiseTLS)
	writeText(t, filepath.Join(tests, "raise-tls.yaml"),
		strings.ReplaceAll(raiseTLSTests, "RESOURCE", storageAccount("stapp", `{"minimumTlsVersion": "TLS1_0"}`)))
	writeAliases(t, filepath.Join(tests, "aliases.json"))
	return []string{definitions, "--tests", tests}
}
