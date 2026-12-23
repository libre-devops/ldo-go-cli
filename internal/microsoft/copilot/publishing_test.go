package copilot

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// The manifest's id as a package writes it: the catalog may give it in other capitals.
var writtenID = strings.ToUpper(manifestID)

func manifestOf(version string) string {
	return `{"id": "` + writtenID + `", "version": "` + version + `", "name": {"short": "Helper"}}`
}

func packageOf(t *testing.T, version string) Package {
	t.Helper()
	found, err := ReadPackage(zipOf(t, "appPackage.zip", copilotfake.Files{"manifest.json": manifestOf(version), "color.png": "png"}))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// held is the catalog's app for the package, its versions given as "1.0.0 published".
func held(versions ...string) CatalogApp {
	app := CatalogApp{ID: appOne, ExternalID: manifestID, Name: "Helper", DistributionMethod: "Organization"}
	for _, version := range versions {
		number, state, _ := strings.Cut(version, " ")
		app.Definitions = append(app.Definitions, AppDefinition{ID: "def-" + number, Version: number, State: state})
	}
	return app
}

func changed(from, to any) changes.Change {
	return changes.Change{Field: "version", Before: from, After: to}
}
func moved(from, to any) changes.Change {
	return changes.Change{Field: "state", Before: from, After: to}
}

func TestAPackageGivesItsBytesAndWhatItsManifestSays(t *testing.T) {
	path := zipOf(t, "appPackage.zip", copilotfake.Files{"manifest.json": manifestOf(" 1.1.0 "), "color.png": "png"})
	found, err := ReadPackage(path)
	content, _ := os.ReadFile(path)
	if err != nil || found.AppID != writtenID || found.Version != "1.1.0" || found.Name != "Helper" || string(found.Content) != string(content) || found.Path != path {
		t.Errorf("read %+v, %v", found, err)
	}
	found, err = ReadPackage(zipOf(t, "a.zip", copilotfake.Files{"manifest.json": "\ufeff" + `{"id": "` + writtenID + `", "version": 2}`}))
	if err != nil || found.Name != writtenID || found.Version != "2" {
		t.Errorf("a byte order mark and no name: %+v, %v", found, err)
	}
}

func TestAPackageThatCannotBeUsedIsRefused(t *testing.T) {
	folder := folderOf(t, "files", copilotfake.Files{"notes.zip": "not a zip"})
	zipped := func(files copilotfake.Files) string { return zipOf(t, "a.zip", files) }
	for path, want := range map[string]string{
		zipped(copilotfake.Files{"folder/manifest.json": "{}"}):                       " has no manifest.json at its root",
		zipped(copilotfake.Files{"manifest.json": "{nope"}):                           ": manifest.json is not JSON: Expecting property name enclosed in double quotes",
		zipped(copilotfake.Files{"manifest.json": "\xff"}):                            ": manifest.json is not JSON: it is not UTF-8 text",
		zipped(copilotfake.Files{"manifest.json": "[]"}):                              ": manifest.json is not a JSON object",
		zipped(copilotfake.Files{"manifest.json": `{"id": "x", "version": "1.0.0"}`}): ": the manifest's id is not a GUID: 'x'",
		zipped(copilotfake.Files{"manifest.json": `{"version": "1.0.0"}`}):            ": the manifest's id is not a GUID: ''",
		zipped(copilotfake.Files{"manifest.json": manifestOf(" ")}):                   ": the manifest gives the app no version",
		filepath.Join(folder, "notes.zip"):                                            " is not a zip",
		filepath.Join(folder, "missing.zip"):                                          "cannot read ",
	} {
		found, err := ReadPackage(path)
		if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %+v, %v", want, found.AppID, err)
		}
	}
}

func TestAPackageTooBigIsNotReadWhole(t *testing.T) {
	lowered(t, &maxFile, 2500)
	manifest := zipOf(t, "a.zip", copilotfake.Files{"manifest.json": strings.Repeat(" ", 3000) + "{}"}) // which packs small
	big := zipOf(t, "b.zip", copilotfake.Files{"manifest.json": "{}", strings.Repeat("a", 5000): ""})
	for path, want := range map[string]string{manifest: manifest + ": manifest.json is too big to read", big: big + " is too big to publish: more than 0 MB"} {
		if found, err := ReadPackage(path); err == nil || err.Error() != want {
			t.Errorf("%s: %+v, %v", want, found.AppID, err)
		}
	}
}

func TestThePackageCheckedIsThePackageSent(t *testing.T) {
	path := zipOf(t, "app.zip", copilotfake.Package())
	given, err := ReadPackage(path)
	if err != nil {
		t.Fatal(err)
	}
	// What the file becomes after it was read is neither checked nor sent.
	copilotfake.Package().Without("declarativeAgent.json").Zip(t, path)
	if found := given.Findings(); Failed(found) || len(found) != 1 || found[0].File != path+"!declarativeAgent.json" {
		t.Errorf("found %+v", found)
	}
	if now := validated(t, false, path); !Failed(now) {
		t.Errorf("the file has changed: %+v", now)
	}
	again, err := ReadPackage(path)
	if err != nil || !reflect.DeepEqual(again.Findings(), validated(t, false, path)) {
		t.Errorf("found %+v, %v", again.Findings(), err)
	}
}

func TestANewAppIsPublishedOrSubmittedForReview(t *testing.T) {
	given := packageOf(t, "1.1.0")
	if got := PlanNew(given, nil, false).Changes; !reflect.DeepEqual(got, []changes.Change{changed(nil, "1.1.0"), moved(nil, "published")}) {
		t.Errorf("published: %+v", got)
	}
	if got := PlanNew(given, nil, true).Changes[1]; got != moved(nil, "submitted") {
		t.Errorf("for review: %+v", got)
	}
	for problem, planned := range map[string]Plan{
		"in the catalog already as " + appOne + " (a new version goes with --update " + appOne + ")":          PlanNew(given, []CatalogApp{held("1.0.0 published")}, false),
		"given the version 0.9.0, and the catalog takes none starting with 0":                                 PlanNew(packageOf(t, "0.9.0"), nil, false),
		"given the version '1.0.0-beta', and the catalog takes only numbers separated by dots, such as 1.2.0": PlanNew(packageOf(t, "1.0.0-beta"), nil, false),
	} {
		if planned.Problem != problem || len(planned.Changes) > 0 {
			t.Errorf("%+v, want %s", planned.Plan, problem)
		}
	}
}

func TestANewVersionShowsTheVersionFromAndTo(t *testing.T) {
	given := packageOf(t, "1.1.0")
	for name, tc := range map[string]struct {
		app    CatalogApp
		review bool
		want   []changes.Change
	}{
		"after one published": {held("1.0.0 published"), false, []changes.Change{changed("1.0.0", "1.1.0")}},
		"after one rejected":  {held("1.0.0 published", "1.0.1 rejected"), true, []changes.Change{changed("1.0.1", "1.1.0"), moved("rejected", "submitted")}},
		"with none read":      {held(), false, []changes.Change{changed(nil, "1.1.0"), moved(nil, "published")}},
		"there already":       {held("1.0.0 published", "1.1.0 published"), false, nil},
		"there, for review":   {held("1.1.0 published"), true, nil},
		"waiting, for review": {held("1.1.0 submitted"), true, nil},
	} {
		planned := PlanUpdate(given, tc.app, tc.review)
		if planned.Problem != "" || !reflect.DeepEqual(planned.Changes, tc.want) || planned.App.ID != appOne {
			t.Errorf("%s: %+v", name, planned.Plan)
		}
	}
}

func TestAVersionThatCannotBePublishedIsLeftAlone(t *testing.T) {
	given := packageOf(t, "1.1.0")
	store, another := held(), held()
	store.DistributionMethod, another.ExternalID = "store", appTwo
	for problem, planned := range map[string]Plan{
		"waiting for review of version 1.1.0 already":                                                          PlanUpdate(given, held("1.1.0 submitted"), false),
		"rejected at version 1.1.0 (a later version can be published)":                                         PlanUpdate(given, held("1.1.0 rejected"), false),
		"at version 1.1.0 in the catalog already (state unknown)":                                              PlanUpdate(given, held("1.1.0"), false),
		"at version 1.2.0 in the catalog already, later than the package's 1.1.0":                              PlanUpdate(given, held("1.1.0 published", "1.2.0 published"), false),
		"a store app, which only its publisher updates":                                                        PlanUpdate(given, store, false),
		"given the version 0.2.0, and the catalog takes none starting with 0":                                  PlanUpdate(packageOf(t, "0.2.0"), held(), false),
		"published from another manifest: the app's manifest id is " + appTwo + ", the package's " + writtenID: PlanUpdate(given, another, false),
	} {
		if planned.Problem != problem || len(planned.Changes) > 0 {
			t.Errorf("%+v, want %s", planned.Plan, problem)
		}
	}
}

// publisher keeps what it was asked to publish, and fails when told to.
type publisher struct {
	asked []string
	fails bool
}

func (p *publisher) Publish(_ context.Context, content []byte, review bool) (CatalogApp, error) {
	_, err := p.Update(context.Background(), "a new app", content, review)
	return CatalogApp{}, err
}

func (p *publisher) Update(_ context.Context, ref string, content []byte, review bool) (*AppDefinition, error) {
	said := ref + ", " + string(content[:2])
	if review {
		said += ", for review"
	}
	p.asked = append(p.asked, said)
	if p.fails {
		return nil, errs.APIf("refused")
	}
	return nil, nil
}

func TestPlansAreCarriedOutOnlyWithWrite(t *testing.T) {
	given := packageOf(t, "1.1.0")
	plans := []Plan{PlanNew(given, nil, false), PlanUpdate(given, held("1.0.0 published"), false), PlanUpdate(given, held("1.1.0 published"), false),
		PlanNew(given, nil, true)}
	carried := func(client *publisher, write bool, limit int) ([]string, *errs.Error, error) {
		outcomes, stopped, err := CarryOut(context.Background(), client, plans, write, limit)
		results := []string{}
		for _, outcome := range outcomes {
			results = append(results, outcome.Result)
		}
		return results, stopped, err
	}
	client := &publisher{}
	results, stopped, err := carried(client, false, 1)
	if !reflect.DeepEqual(results, []string{changes.ToChange, changes.ToChange, changes.AsAsked, changes.ToChange}) || stopped != nil || err != nil || client.asked != nil {
		t.Errorf("without write: %v, %v, %v; sent %v", results, stopped, err, client.asked)
	}
	if _, _, err := carried(client, true, 2); err == nil || err.Error() != "3 apps would change, and the most in one run is 2" || client.asked != nil {
		t.Errorf("over the limit: %v; sent %v", err, client.asked)
	}
	results, stopped, err = carried(client, true, changes.MaxChanges)
	if !reflect.DeepEqual(results, []string{changes.Changed, changes.Changed, changes.AsAsked, SubmittedForReview}) || stopped != nil || err != nil ||
		!reflect.DeepEqual(client.asked, []string{"a new app, PK", appOne + ", PK", "a new app, PK, for review"}) {
		t.Errorf("with write: %v, %v, %v; sent %v", results, stopped, err, client.asked)
	}
	client = &publisher{fails: true}
	results, stopped, err = carried(client, true, changes.MaxChanges)
	if !reflect.DeepEqual(results, []string{changes.Failed, changes.NotAttempted, changes.AsAsked, changes.NotAttempted}) || stopped == nil || err != nil || len(client.asked) != 1 {
		t.Errorf("refused: %v, %v, %v; sent %v", results, stopped, err, client.asked)
	}
}
