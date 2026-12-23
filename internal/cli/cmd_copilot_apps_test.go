package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

// The twins of the Python's tests/cli/commands/copilot/test_apps.py, over a fake app
// catalog. The packages are real ones here: they pass the offline check, or are refused.

// publishable is a package that passes the offline check, of version 1.1.0, zipped as
// appPackage.zip.
func publishable(t *testing.T) string {
	t.Helper()
	manifest := copilotfake.Replaced(t, copilotfake.Manifest("1.25"), `"version": "1.0.0"`, `"version": "1.1.0"`)
	return copilotfake.Package().With(copilotfake.Files{"manifest.json": manifest}).Zip(t, filepath.Join(t.TempDir(), "appPackage.zip"))
}

func inCatalog(versions ...copilotfake.Version) map[string]any {
	return copilotfake.App(copilotfake.CatalogID, versions...)
}

var (
	oneOhPublished = copilotfake.Version{Version: "1.0.0", State: "published"}
	oneOnePending  = copilotfake.Version{Version: "1.1.0", State: "submitted"}
)

func TestAppsListGivesEachAppItsLatestVersionAndBothIDs(t *testing.T) {
	h := newHarness(t, copilotfake.NewCatalog(t, inCatalog(oneOhPublished, oneOnePending), inCatalog()).Handler)
	want := []string{"APP,VERSION,STATE,CHANGED,ID,MANIFEST ID",
		"Hunt Author,1.1.0,submitted,2026-09-20 10:00 (4d 02h ago)," + copilotfake.CatalogID + "," + copilotfake.AppID,
		"Hunt Author,-,-,-," + copilotfake.CatalogID + "," + copilotfake.AppID}
	if got := lines(h.ok("copilot", "apps", "list", "-o", "csv")); !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	contains(t, h.err.String(), "2 app(s) in the catalog (profile dev)")
}

func TestAppsListAsJSONHasEveryVersion(t *testing.T) {
	h := newHarness(t, copilotfake.NewCatalog(t, inCatalog(oneOhPublished), inCatalog()).Handler)
	want := []map[string]any{
		{"name": "Hunt Author", "id": copilotfake.CatalogID, "manifest_id": copilotfake.AppID, "distribution_method": "organization",
			"version": "1.0.0", "state": "published", "versions": []any{map[string]any{"id": "def-1.0.0", "version": "1.0.0",
				"state": "published", "short_description": "Writes hunting queries", "changed": "2026-09-20T10:00:00Z"}}},
		{"name": "Hunt Author", "id": copilotfake.CatalogID, "manifest_id": copilotfake.AppID, "distribution_method": "organization",
			"version": nil, "state": nil, "versions": []any{}},
	}
	if got := records(t, h.ok("copilot", "apps", "list", "-o", "json")); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestAppsShowGivesTheAppAndItsVersionsNewestFirst(t *testing.T) {
	h := newHarness(t, copilotfake.NewCatalog(t, inCatalog(oneOhPublished, copilotfake.Version{Version: "1.1.0", State: "rejected"})).Handler)
	shown := h.ok("copilot", "apps", "show", copilotfake.CatalogID)
	contains(t, shown, "Manifest ID   "+copilotfake.AppID, "Distribution  Organization", "State         rejected")
	_, versions, _ := strings.Cut(shown, "\nVersions\n")
	if first, second := strings.Index(versions, "1.1.0"), strings.Index(versions, "1.0.0"); first < 0 || second < first {
		t.Errorf("versions:\n%s", versions)
	}
	contains(t, h.ok("copilot", "apps", "show", copilotfake.AppID, "-o", "json"), `"state": "rejected"`)
	contains(t, h.ok("copilot", "apps", "show", copilotfake.AppID, "-o", "csv"), "Hunt Author,1.1.0,rejected,")
	h = newHarness(t, copilotfake.NewCatalog(t, inCatalog()).Handler)
	contains(t, h.ok("copilot", "apps", "show", copilotfake.AppID), "Version       -", "Changed       -")
	h = newHarness(t, copilotfake.NewCatalog(t).Handler)
	contains(t, h.fails(ExitError, "copilot", "apps", "show", copilotfake.CatalogID), "no app in the catalog has the id")
}

func TestWithoutWritePublishOnlySaysWhatItWouldPublish(t *testing.T) {
	catalog := copilotfake.NewCatalog(t)
	h := newHarness(t, catalog.Handler)
	if code := h.run("copilot", "apps", "publish", publishable(t), "-o", "csv"); code != ExitAttention {
		t.Fatalf("exit %d\n%s", code, h.err)
	}
	want := []string{"APP,PACKAGE,CHANGE,FROM,TO,RESULT", "Hunt Author,appPackage.zip,version,-,1.1.0,to change",
		"Hunt Author,appPackage.zip,state,-,published,to change"}
	if got := lines(h.out.String()); !reflect.DeepEqual(got, want) || len(catalog.Sent) > 0 {
		t.Errorf("%q; sent %v", got, catalog.Sent)
	}
	contains(t, h.err.String(), "1 app(s) to change, 0 as asked already (--write makes the changes)")
}

func TestPublishWithWriteSendsTheZip(t *testing.T) {
	catalog, path := copilotfake.NewCatalog(t), publishable(t)
	h := newHarness(t, catalog.Handler)
	want := []map[string]any{{"app": "Hunt Author", "package": "appPackage.zip", "result": "changed", "changes": []any{
		map[string]any{"field": "version", "from": nil, "to": "1.1.0"}, map[string]any{"field": "state", "from": nil, "to": "published"}}}}
	if got := records(t, h.ok("copilot", "apps", "publish", path, "--write", "-o", "json")); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []copilotfake.Sent{{Path: copilotfake.AppsPath, ContentType: "application/zip", Body: string(content)}}; !reflect.DeepEqual(catalog.Sent, want) {
		t.Errorf("sent %d", len(catalog.Sent))
	}
}

func TestUpdatePublishesANewVersionOfTheApp(t *testing.T) {
	catalog, path := copilotfake.NewCatalog(t, inCatalog(oneOhPublished)), publishable(t)
	h := newHarness(t, catalog.Handler)
	got := lines(h.ok("copilot", "apps", "publish", path, "--update", copilotfake.CatalogID, "--write", "-o", "csv"))
	if !reflect.DeepEqual(got[1:], []string{"Hunt Author,appPackage.zip,version,1.0.0,1.1.0,changed"}) || len(catalog.Sent) != 1 ||
		catalog.Sent[0].Path != copilotfake.AppsPath+"/"+copilotfake.CatalogID+"/appDefinitions" {
		t.Errorf("%q", got)
	}
	// For review, it waits for an administrator, and so does the run.
	if code := h.run("copilot", "apps", "publish", path, "--update", copilotfake.AppID, "--review", "--write", "-o", "csv"); code != ExitAttention {
		t.Fatalf("exit %d\n%s", code, h.err)
	}
	contains(t, h.out.String(), "state,published,submitted,submitted for review")
	contains(t, h.err.String(), "1 app(s) submitted for review")
	if len(catalog.Sent) != 2 || catalog.Sent[1].Query != "requiresReview=true" {
		t.Errorf("sent %d", len(catalog.Sent))
	}
}

func TestWhatTheCatalogHasAlreadyIsLeftAlone(t *testing.T) {
	path := publishable(t)
	catalog := copilotfake.NewCatalog(t, inCatalog(oneOhPublished, copilotfake.Version{Version: "1.1.0", State: "published"}))
	h := newHarness(t, catalog.Handler)
	if code := h.run("copilot", "apps", "publish", path, "--write", "-o", "csv"); code != ExitAttention {
		t.Fatalf("exit %d\n%s", code, h.err)
	}
	contains(t, strings.Join(strings.Fields(h.err.String()), " "), "app Hunt Author was in the catalog already as "+copilotfake.CatalogID+
		" (a new version goes with --update "+copilotfake.CatalogID+"): left alone")
	got := lines(h.ok("copilot", "apps", "publish", path, "--update", copilotfake.CatalogID, "--write", "-o", "csv"))
	if !reflect.DeepEqual(got[1:], []string{"Hunt Author,appPackage.zip,-,-,-,as asked already"}) || len(catalog.Sent) > 0 {
		t.Errorf("%q; sent %d", got, len(catalog.Sent))
	}
	h.fails(ExitError, "copilot", "apps", "publish", path, "--update", "")
}

func TestAPackageThatFailsTheOfflineCheckIsRefused(t *testing.T) {
	manifest := copilotfake.Manifest("1.25")
	for _, page := range []string{"websiteUrl", "privacyUrl", "termsOfUseUrl"} {
		manifest = copilotfake.Replaced(t, manifest, `"`+page+`": "https:`, `"`+page+`": "http:`)
	}
	path := copilotfake.Package().With(copilotfake.Files{"manifest.json": manifest, "notes.md": "x"}).Without("color.png", "outline.png").
		Zip(t, filepath.Join(t.TempDir(), "appPackage.zip"))
	catalog := copilotfake.NewCatalog(t)
	h := newHarness(t, catalog.Handler)
	message, hint := problem(h.fails(ExitError, "copilot", "apps", "publish", path, "--write"))
	if !strings.HasPrefix(message, path+" fails ") || strings.Count(message, "; ") != 3 || !strings.Contains(message, "; and ") || !strings.HasSuffix(message, " more") {
		t.Errorf("%q", message)
	}
	contains(t, message, "check(s): "+path+"!manifest.json $.")
	if hint != "see them all with "+brand.Suggest("copilot validate "+path) {
		t.Errorf("%q", hint)
	}
	if len(h.transport.Seen()) > 0 {
		t.Error("the catalog was asked")
	}
	// A warning does not stop it.
	path = copilotfake.Package().With(copilotfake.Files{"notes.md": "x"}).Zip(t, path)
	if code := h.run("copilot", "apps", "publish", path); code != ExitAttention {
		t.Errorf("exit %d\n%s", code, h.err)
	}
}

func TestAnApplicationsSignInPublishesNothing(t *testing.T) {
	catalog, path := copilotfake.NewCatalog(t), publishable(t)
	h := newHarness(t, catalog.Handler)
	for _, auth := range []string{"client-secret", "workload-identity", "managed-identity"} {
		h.config(testConfig + "\n[microsoft.profiles.app]\ntenant_id = \"" + testTenant + "\"\nclient_id = \"44444444-4444-4444-4444-444444444444\"\nauth = \"" + auth + "\"\n")
		message, hint := problem(h.fails(ExitError, "copilot", "apps", "publish", path, "--write", "-p", "app"))
		if message != "profile 'app' signs in as an application (auth = '"+auth+"')" || !strings.Contains(hint, "no application permission") {
			t.Errorf("%q, hint %q", message, hint)
		}
	}
	// So does an Azure CLI signed in as a service principal, which only its token says.
	h.tokens.Claims = appClaims(testTenant, "AppCatalog.ReadWrite.All")
	message, hint := problem(h.fails(ExitError, "copilot", "apps", "publish", path, "--write"))
	if message != "profile 'dev' signs in as an application" || !strings.Contains(hint, "no application permission") {
		t.Errorf("%q, hint %q", message, hint)
	}
	if len(h.transport.Seen()) > 0 {
		t.Error("the catalog was asked")
	}
}

func TestAPackageToPublishIsAFileThatIsThere(t *testing.T) {
	folder := t.TempDir()
	h := newHarness(t, nil)
	contains(t, usageError(h.fails(ExitUsage, "copilot", "apps", "publish", filepath.Join(folder, "missing.zip"))), "does not exist")
	contains(t, usageError(h.fails(ExitUsage, "copilot", "apps", "publish", folder)), "is a directory")
	contains(t, usageError(h.fails(ExitUsage, "copilot", "apps", "publish", publishable(t), "--max-changes", "0")), "--max-changes")
}

func TestARefusedPublishIsShownThenSaid(t *testing.T) {
	catalog, refused := copilotfake.NewCatalog(t), httpfake.GraphError(403, "Forbidden", "Go away")
	catalog.Answer = &refused
	h := newHarness(t, catalog.Handler)
	contains(t, h.fails(ExitError, "copilot", "apps", "publish", publishable(t), "--write", "-o", "csv"),
		"changed 0 app(s); 0 as asked already", "Go away", "AppCatalog.ReadWrite.All")
	contains(t, h.out.String(), "Hunt Author,appPackage.zip,version,-,1.1.0,failed")
}
