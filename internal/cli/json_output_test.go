package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/atlassianfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/graphfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/snowfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
)

// -o json is a contract with scripts. Every command's shape (its keys and the type of
// each value, nested) is recorded in testdata/json-output.json, and a change to one fails
// here until it is recorded on purpose with LDO_RECORD_JSON_OUTPUT=1 (just record-json)
// and noted in the changelog.

const shapesFile = "testdata/json-output.json"

type shapeCase struct {
	args    []string
	handler func() httpfake.Handler
	stdin   string
	// with builds the handler from the test, for fixtures read from files.
	with func(t *testing.T) func() httpfake.Handler
	// env is the environment the command sees.
	env map[string]string
	// setup readies the harness, and is more arguments, left out of the recorded name
	// (a folder made for the test).
	setup func(t *testing.T, h *harness) []string
}

// secretsKept is profiles that name secrets, a keychain that holds them, and one whose secret a
// command prints, which only your own config file can name.
func secretsKept(t *testing.T, h *harness) []string {
	h.rt.ConfigPath = commandfake.OwnConfig(t, keptSecrets+`
[microsoft.profiles.vault]
tenant_id = "`+testTenant+`"
auth = "client-secret"
client_id = "44444444-4444-4444-4444-444444444444"
client_secret_command = `+commandfake.TOML(commandfake.Printing(t, "app-secret"))+"\n")
	h.keychain.Saved = map[string]string{"soc-app": "s", "snow-dev": "s", "jira": "s"}
	return nil
}

// exportFolder is a folder to export to.
func exportFolder(t *testing.T, _ *harness) []string {
	return []string{"--out", filepath.Join(t.TempDir(), "export")}
}

// logicAppRun is a definition to run offline, with its trigger and a mock for each call
// out: the files the Python's case writes (the Logic Apps package keeps them, as the
// Python wrote them).
func logicAppRun(t *testing.T, _ *harness) []string {
	folder := t.TempDir()
	written := func(name, text string) string {
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	copied := func(name, from string) string {
		data, err := os.ReadFile(filepath.Join("..", "microsoft", "logicapps", "testdata", from))
		if err != nil {
			t.Fatal(err)
		}
		return written(name, string(data))
	}
	return []string{copied("handler.json", "handler.json"), "--trigger", written("trigger.json", `{"id": 42}`),
		"--mock", "Read=" + copied("read.json", "read-result.json"), "--mock", "Create=" + copied("created.json", "created-result.json")}
}

// terraformModule is a module to sort or document, with the tools on PATH.
func terraformModule(t *testing.T, h *harness) []string {
	tools := terraformfake.New("terraform", "terraform-docs")
	h.rt.LookPath, h.rt.Runner = tools.LookPath, tools
	return []string{terraformfake.WriteModule(t, filepath.Join(t.TempDir(), "module"))}
}

// terraformCoverage is a module with a problem in a resource, and one in its exclusions
// file, which has no line, resource or provider.
func terraformCoverage(t *testing.T, h *harness) []string {
	tools := terraformfake.New("terraform")
	h.rt.LookPath, h.rt.Runner = tools.LookPath, tools
	return []string{coverageModule(t, "module", coverageStale, true)}
}

// terraformPolicies is policies with findings that have a line and findings that have none,
// from each check that gives both.
func terraformPolicies(t *testing.T, h *harness) []string {
	h.has("terraform", "tfpolicy")
	return []string{terraformfake.WritePolicies(t, t.TempDir(), map[string]string{
		"a.policy.hcl":          strings.Replace(terraformfake.Policy{Name: "Pinned"}.Text(), "{\n", "{ \n", 1),
		"a.policytest.hcl":      terraformfake.TestsOf(`"a.policy.hcl"`, terraformfake.Versioned),
		"near.policies.hcl":     "",
		"untested/b.policy.hcl": terraformfake.Policy{}.Text(),
	})}
}

// invalidPolicies is policies that tfpolicy refuses.
func invalidPolicies(t *testing.T, h *harness) []string {
	h.has("tfpolicy")
	return []string{terraformfake.WritePolicies(t, t.TempDir(), map[string]string{"a.policy.hcl": notValid})}
}

// kustoShapes is a fake Kusto emulator, for the commands that test rules and hunts: it
// answers as the rule's query would, so the hunt's first case fails, with why.
func kustoShapes() httpfake.Handler { return kustofake.New(nil).Handler }

// continuousRules is a folder holding the fake's rule, run continuously.
func continuousRules(t *testing.T, _ *harness) []string {
	rules, _ := kustofake.WriteSuite(t, t.TempDir(), strings.Replace(kustofake.Rule, "PT1H", "PT0S", 1), kustofake.Tests)
	return []string{rules}
}

// detectionSuite is the fake's rule and its tests, with one case more that cannot be read.
func detectionSuite(t *testing.T, _ *harness) []string {
	rules, tests := kustofake.WriteSuite(t, t.TempDir(), kustofake.Rule, kustofake.Tests+"  - name: broken\n    expect: maybe\n")
	return []string{rules, "--tests", tests}
}

// huntSuite is the fake's hunt and its tests, with one case more that cannot be read.
func huntSuite(t *testing.T, _ *harness) []string {
	hunts, tests := kustofake.WriteHunts(t, t.TempDir(), kustofake.Hunt, kustofake.HuntTests+"  - expect: maybe\n")
	return []string{hunts, "--tests", tests}
}

// queryShapes is a fake Kusto emulator that answers as a Copilot agent's query would.
func queryShapes() httpfake.Handler { return kustofake.New(kustofake.OpenIncidents).Handler }

// querySuite is the fake's query and its tests, with one case more that cannot be read.
func querySuite(t *testing.T, _ *harness) []string {
	paths := kustofake.WriteQueries(t, t.TempDir(), kustofake.QueryTests+"  - expect: maybe\n")
	return []string{paths.Folder, "--tests", paths.Tests, "--tables", paths.Tables}
}

// brokenPackage is an app package of an old version, with a file its manifest does not name.
func brokenPackage(t *testing.T, _ *harness) []string {
	files := copilotfake.Files{"manifest.json": copilotfake.Manifest("1.18"), "notes.md": "not named"}
	return []string{copilotfake.Package().With(files).Zip(t, filepath.Join(t.TempDir(), "broken.zip"))}
}

func packageToPublish(t *testing.T, _ *harness) []string {
	return []string{copilotfake.Package().Zip(t, filepath.Join(t.TempDir(), "app.zip"))}
}

// catalogShapes is an app catalog with one app, and emptyCatalog one with none.
func catalogShapes(t *testing.T) func() httpfake.Handler {
	app := copilotfake.App(copilotfake.CatalogID, copilotfake.Version{Version: "1.0.0", State: "published"})
	return func() httpfake.Handler { return copilotfake.NewCatalog(t, app).Handler }
}

func emptyCatalog(t *testing.T) func() httpfake.Handler {
	return func() httpfake.Handler { return copilotfake.NewCatalog(t).Handler }
}

// siteShapes is a fake Atlassian site, for the jira and confluence commands.
func siteShapes() httpfake.Handler { return atlassianfake.New().Handler }

// snowShapes is a fake ServiceNow instance, for the snow commands.
func snowShapes() httpfake.Handler { return snowfake.New().AddSecurityIncidents().Handler }

func graphObject(path string, body map[string]any) func() httpfake.Handler {
	return func() httpfake.Handler {
		return httpfake.Routes(httpfake.Route{Match: "GET " + path, Reply: httpfake.JSON(body)})
	}
}

var shapeCases = []shapeCase{
	{args: []string{"profiles"}},
	{args: []string{"secret", "get", "soc-app"}, setup: secretsKept},
	{args: []string{"secret", "list"}, setup: secretsKept},
	{args: []string{"az", "whoami"}},
	{args: []string{"graph", "whoami"}, handler: graphObject("/v1.0/me", map[string]any{"id": "u1", "displayName": "Ana"})},
	{args: []string{"graph", "token"}},
	{args: []string{"graph", "get", "users"}, handler: graphObject("/v1.0/users", graphfake.Page(graphfake.User(1, "ana@corp.example", "Ana")))},
	{args: []string{"graph", "get-user", "ana@corp.example"}, handler: graphObject("/v1.0/users/", graphfake.User(1, "ana@corp.example", "Ana"))},
	{args: []string{"graph", "get-device", "web01"}, handler: graphObject("/v1.0/devices", graphfake.Page(graphfake.Device(1, "web01", testNow)))},
	{args: []string{"graph", "get-group", "Linux servers"}, handler: graphObject("/v1.0/groups", graphfake.Page(graphfake.Group(1, "Linux servers", false)))},
	{args: []string{"graph", "get-app", "billing-api"}, handler: graphObject("/v1.0/applications", graphfake.Page(map[string]any{
		"id": graphfake.ID(1), "appId": graphfake.ID(2), "displayName": "billing-api", "signInAudience": "AzureADMyOrg"}))},
	{args: []string{"graph", "get-sp", "billing-api"}, handler: graphObject("/v1.0/servicePrincipals", graphfake.Page(map[string]any{
		"id": graphfake.ID(1), "appId": graphfake.ID(2), "displayName": "billing-api", "servicePrincipalType": "Application"}))},
	{args: []string{"graph", "hunt", "DeviceInfo"}, handler: func() httpfake.Handler {
		return httpfake.Routes(httpfake.Route{Match: "POST /v1.0/security/runHuntingQuery", Reply: httpfake.JSON(map[string]any{
			"schema": []any{map[string]any{"name": "DeviceName"}}, "results": []any{map[string]any{"DeviceName": "web01"}}})})
	}},
	{args: []string{"entra", "devices", "web01", "--group", "Servers"}, handler: entraDirectory},
	{args: []string{"entra", "device-groups", "web01"}, handler: entraDirectory},
	{args: []string{"entra", "group-devices", "Servers"}, handler: entraDirectory},
	{args: []string{"entra", "group-members", "Servers"}, handler: entraDirectory},
	{args: []string{"entra", "user-groups", "ana@corp.example"}, handler: entraDirectory},
	{args: []string{"entra", "user-roles", "ana@corp.example"}, handler: entraDirectory},
	{args: []string{"entra", "sign-ins"}, handler: graphObject("/v1.0/auditLogs/signIns", graphfake.Page(map[string]any{
		"userPrincipalName": "ana@corp.example", "status": map[string]any{"errorCode": 0}}))},
	{args: []string{"entra", "app-credentials", "--all"}, handler: graphObject("/v1.0/applications", graphfake.Page(map[string]any{
		"displayName": "Payroll", "passwordCredentials": []any{map[string]any{"displayName": "ci", "endDateTime": "2027-01-01T00:00:00Z"}}}))},
	{args: []string{"entra", "ca-policies"}, handler: graphObject("/v1.0/identity/conditionalAccess/policies",
		graphfake.Page(map[string]any{"displayName": "MFA", "state": "enabled"}))},
	{args: []string{"entra", "token", "graph"}},
	{args: []string{"xdr", "machines", "web01.corp.example", "nope"}, handler: defender},
	{args: []string{"xdr", "stale"}, handler: defender},
	{args: []string{"xdr", "alerts"}, handler: defender},
	{args: []string{"xdr", "vulns", "web01.corp.example"}, handler: defender},
	{args: []string{"xdr", "indicators"}, handler: defender},
	{args: []string{"xdr", "hunt", "DeviceInfo", "--endpoint"}, handler: defender},
	{args: []string{"xdr", "timeline", "web01"}, handler: defender},
	{args: []string{"xdr", "pivot", "ip", "203.0.113.7"}, handler: pivotTenant},
	{args: []string{"xdr", "incidents", "top"}, handler: incidentQueue},
	{args: []string{"xdr", "incidents", "latest"}, handler: incidentQueue},
	{args: []string{"xdr", "incidents", "list"}, handler: incidentQueue},
	{args: []string{"xdr", "incidents", "summary"}, handler: incidentQueue},
	{args: []string{"xdr", "incidents", "show", "42"}, handler: incidentQueue},
	// Without --write, so each says what it would change about an incident nobody has
	// worked on, which has one tag of its own.
	{args: []string{"xdr", "incidents", "assign", "1", "--to", "ana@corp.example"}, with: incidentToChange},
	{args: []string{"xdr", "incidents", "status", "1", "--to", "in-progress"}, with: incidentToChange},
	{args: []string{"xdr", "incidents", "classify", "1", "--as", "true-positive", "--determination", "phishing"}, with: incidentToChange},
	{args: []string{"xdr", "incidents", "close", "1", "--as", "false-positive", "--determination", "not-malicious",
		"--comment", "A known scanner"}, with: incidentToChange},
	{args: []string{"xdr", "incidents", "comment", "1", "-m", "Seen it"}, with: incidentToChange},
	{args: []string{"xdr", "incidents", "tag", "1", "--add", "vip", "--remove", "pci"}, with: incidentToChange},
	{args: []string{"xdr", "detections", "list"}, with: detectionRules},
	{args: []string{"xdr", "detections", "show", "42"}, with: detectionRules},
	// A rule run continuously, which Defender would refuse; a rule with tests that pass and
	// one case that cannot be read, so every key is filled and null; and a hunt with the same.
	{args: []string{"xdr", "detections", "check"}, setup: continuousRules},
	{args: []string{"xdr", "detections", "test"}, handler: kustoShapes, setup: detectionSuite},
	{args: []string{"xdr", "hunts", "test"}, handler: kustoShapes, setup: huntSuite},
	// A package that breaks a rule, one that can be published, and a query with tests.
	{args: []string{"copilot", "validate", "--store"}, setup: brokenPackage},
	{args: []string{"copilot", "test"}, handler: queryShapes, setup: querySuite},
	{args: []string{"copilot", "apps", "list"}, with: catalogShapes},
	{args: []string{"copilot", "apps", "show", copilotfake.CatalogID}, with: catalogShapes},
	{args: []string{"copilot", "apps", "publish"}, with: emptyCatalog, setup: packageToPublish},
	{args: []string{"intune", "devices", "laptop-042", "laptop-099"}, handler: intuneDevicesFake},
	{args: []string{"azure", "subscriptions"}, handler: arm},
	{args: []string{"azure", "resource-graph", "resources"}, handler: arm},
	{args: []string{"azure", "rbac", "ana@corp.example"}, handler: arm},
	{args: []string{"azure", "secure-score"}, handler: arm},
	{args: []string{"azure", "recommendations"}, handler: arm},
	{args: []string{"azure", "defender-plans"}, handler: arm},
	{args: []string{"azure", "parse-id", "/subscriptions/22222222-2222-2222-2222-222222222222/resourceGroups/rg/providers/Microsoft.Web/sites/app"}},
	{args: []string{"azure", "automation", "accounts"}, handler: arm},
	{args: []string{"azure", "automation", "jobs", "aa-ops"}, handler: arm},
	{args: []string{"azure", "automation", "logs", "aa-ops"}, handler: arm},
	{args: []string{"azure", "policy", "aliases", "Microsoft.Storage/storageAccounts"}, handler: providerRoutes},
	{args: []string{"azure", "policy", "eval"}, setup: policyEvalFiles},
	{args: []string{"azure", "policy", "test"}, setup: policyTestSuite},
	{args: []string{"keyvault", "expiry", "kv-app"}, handler: vaultsAndWorkspaces},
	{args: []string{"logs", "query", "Heartbeat", "-w", testWorkspace}, handler: vaultsAndWorkspaces},
	{args: []string{"logs", "ingestion", "-w", testWorkspace}, handler: vaultsAndWorkspaces},
	{args: []string{"pim", "eligible"}, handler: pimTenant(false)},
	{args: []string{"pim", "active"}, handler: pimTenant(false)},
	{args: []string{"pim", "requests"}, handler: pimTenant(false)},
	{args: []string{"pim", "approvals"}, handler: pimTenant(false)},
	{args: []string{"pim", "settings", "Global Administrator"}, handler: pimTenant(false)},
	{args: []string{"pim", "activate", "--group", "Platform Admins", "--reason", "On call"}, with: pimToActivate, setup: pimSignedInAsMe},
	{args: []string{"pim", "deactivate", "Global Reader"}, with: pimToDeactivate, setup: pimSignedInAsMe},
	{args: []string{"logicapp", "check", "testdata/logicapps/code-view.json"}},
	{args: []string{"logicapp", "params", "testdata/logicapps/code-view.json"}},
	{args: []string{"logicapp", "references", "testdata/logicapps/references.json"}},
	{args: []string{"logicapp", "connections", "testdata/logicapps/code-view.json"}},
	{args: []string{"logicapp", "order", "testdata/logicapps/flows"}},
	{args: []string{"logicapp", "diff", "testdata/logicapps/arm.json", "testdata/logicapps/bare.json"}},
	{args: []string{"logicapp", "eval"}, setup: logicAppRun},
	{args: []string{"logicapp", "validate", "testdata/logicapps/arm.json", "-g", "rg-int"}, handler: logicAppsInAzure},
	{args: []string{"logicapp", "export", "-g", "rg-int", "--name", "router"}, handler: logicAppsInAzure, setup: exportFolder},
	// Nearly JSON (a comment, an error, and a key given twice, a warning); what is laid over
	// it (a value changed and a key added, so from is null there); YAML with an anchor
	// merged in; and YAML Terraform reads differently (a warning) that then is not YAML.
	{args: []string{"json", "check", "testdata/documents/messy.json"}},
	{args: []string{"json", "get", "testdata/documents/messy.json", "a", "--repair"}},
	{args: []string{"json", "merge", "testdata/documents/messy.json", "testdata/documents/overlay.json", "--repair", "--changes"}},
	{args: []string{"yaml", "get", "testdata/documents/pipeline.yml", "jobs[].name"}},
	{args: []string{"yaml", "check", "testdata/documents/surprises.yaml"}},
	{args: []string{"news", "messages"}, handler: (&board{}).handler},
	{args: []string{"news", "message", "MC3"}, handler: (&board{}).handler},
	{args: []string{"planner", "plans"}, handler: (&board{}).handler},
	{args: []string{"planner", "buckets", "Operations"}, handler: (&board{}).handler},
	{args: []string{"planner", "tasks", "Operations"}, handler: (&board{}).handler},
	{args: []string{"planner", "add-news", "Operations", "--bucket", "Message Center"}, handler: (&board{}).handler},
	{args: []string{"planner", "add-rollup", "Operations", "--bucket", "Message Center"}, handler: (&board{}).handler},
	{args: []string{"devices", "check", "web01", "web02", "--intune"}, handler: fleet(nil)},
	{args: []string{"devices", "watch", "web01", "--max-passes", "1"}, handler: fleet(nil)},
	{args: []string{"devices", "show", "web01", "--intune"}, handler: fleet(nil)},
	{args: []string{"devices", "av-signature", "web01", "web02", "--at-least", "1.0"}, handler: fleet(nil)},
	{args: []string{"network", "test", "--url", "https://unreachable.corp.example/"}, handler: func() httpfake.Handler { return services }},
	{args: []string{"snow", "whoami"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "token"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "instance"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "apps", "--all"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "sir", "fields"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "sir", "choices"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "sir", "list", "--all"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"snow", "sir", "raise", "Phishing email", "-s", "severity=High"}, handler: snowShapes, env: snowOAuth},
	{args: []string{"jira", "whoami"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "issues"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "issue", "OPS-1"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "projects"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "assign", "OPS-2", "--to", "ben@corp.example"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "transition", "OPS-1", "--to", "In Progress"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "label", "OPS-1", "--add", "vip", "--remove", "linux"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"jira", "comment", "OPS-2", "-m", "Seen it"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"confluence", "spaces"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"confluence", "pages"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"confluence", "page", "101"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"confluence", "search", "type = page"}, handler: siteShapes, env: atlassianfake.Env},
	{args: []string{"terraform", "sort"}, setup: terraformModule},
	{args: []string{"terraform", "docs"}, setup: terraformModule},
	{args: []string{"terraform", "coverage"}, setup: terraformCoverage},
	{args: []string{"terraform", "policy", "check"}, setup: terraformPolicies},
	{args: []string{"terraform", "policy", "lint"}, setup: terraformPolicies},
	{args: []string{"terraform", "policy", "validate"}, setup: invalidPolicies},
	{args: []string{"terraform", "policy", "test"}, setup: terraformPolicies},
	{args: []string{"terraform", "policy", "fmt"}, setup: terraformPolicies},
	{args: []string{"xdr", "analyzer", filepath.Join(analyzerZips, "MDEClientAnalyzerResult.zip"), filepath.Join(analyzerZips, "mde_support.zip")}},
	{args: []string{"entra", "inspect-token"}, stdin: tokenfake.JWT(userClaims(testTenant))},
}

// shape is a JSON value's shape: an object's keys and their shapes, a list's items
// merged into one shape, or a scalar's type.
func shape(value any) any {
	switch v := value.(type) {
	case map[string]any:
		found := map[string]any{}
		for key, item := range v {
			found[key] = shape(item)
		}
		return found
	case []any:
		var merged any
		for _, item := range v {
			merged = merge(merged, shape(item))
		}
		if merged == nil {
			return []any{}
		}
		return []any{merged}
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	}
	return "null"
}

// merge is two shapes as one: objects' keys joined, differing scalars as "a|b".
func merge(a, b any) any {
	if a == nil {
		return b
	}
	objectA, isObjectA := a.(map[string]any)
	objectB, isObjectB := b.(map[string]any)
	if isObjectA && isObjectB {
		joined := map[string]any{}
		for key, value := range objectA {
			joined[key] = value
		}
		for key, value := range objectB {
			joined[key] = merge(joined[key], value)
		}
		return joined
	}
	listA, isListA := a.([]any)
	listB, isListB := b.([]any)
	if isListA && isListB {
		if len(listA) == 0 {
			return listB
		}
		if len(listB) == 0 {
			return listA
		}
		return []any{merge(listA[0], listB[0])}
	}
	textA, _ := json.Marshal(a)
	textB, _ := json.Marshal(b)
	if string(textA) == string(textB) {
		return a
	}
	kinds := strings.Split(strings.Trim(string(textA), `"`)+"|"+strings.Trim(string(textB), `"`), "|")
	sort.Strings(kinds)
	var unique []string
	for _, kind := range kinds {
		if len(unique) == 0 || unique[len(unique)-1] != kind {
			unique = append(unique, kind)
		}
	}
	return strings.Join(unique, "|")
}

func TestJSONOutputShapes(t *testing.T) {
	found := map[string]any{}
	for _, test := range shapeCases {
		name := strings.ReplaceAll(strings.Join(test.args, " "), analyzerZips+string(filepath.Separator), "")
		var handler httpfake.Handler
		if test.with != nil {
			test.handler = test.with(t)
		}
		if test.handler != nil {
			handler = test.handler()
		}
		h := newHarness(t, handler)
		h.stdin = test.stdin
		for key, value := range test.env {
			h.env[key] = value
		}
		args := test.args
		if test.setup != nil {
			args = append(slices.Clone(args), test.setup(t, h)...)
		}
		code := h.run(append(args, "-o", "json")...)
		if code != ExitOK && code != ExitAttention {
			t.Errorf("%s exited %d: %s", name, code, h.err)
			continue
		}
		var value any
		if err := json.Unmarshal(h.out.Bytes(), &value); err != nil {
			t.Errorf("%s is not JSON: %v\n%s", name, err, h.out)
			continue
		}
		found[name] = shape(value)
	}
	encoded, err := json.MarshalIndent(found, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("LDO_RECORD_JSON_OUTPUT") != "" {
		if err := os.WriteFile(filepath.FromSlash(shapesFile), append(encoded, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	recorded, err := os.ReadFile(filepath.FromSlash(shapesFile))
	if err != nil {
		t.Fatalf("no recorded shapes: run just record-json (%v)", err)
	}
	var want map[string]any
	if err := json.Unmarshal(recorded, &want); err != nil {
		t.Fatal(err)
	}
	for name, got := range found {
		wantText, _ := json.Marshal(want[name])
		gotText, _ := json.Marshal(got)
		if string(wantText) != string(gotText) {
			t.Errorf("the JSON of %q changed; if that is meant, record it with just record-json and note it in the changelog\nwant %s\ngot  %s",
				name, wantText, gotText)
		}
	}
	for name := range want {
		if _, ok := found[name]; !ok {
			t.Errorf("%q is recorded but no longer run", name)
		}
	}
}
