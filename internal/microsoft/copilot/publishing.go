package copilot

// Publishing an app package to the organisation's app catalog, or a new version of an app
// already there.
//
// ReadPackage reads what a plan needs from the package's manifest.json: the app's id,
// version and name. PlanNew and PlanUpdate compare the package with the catalog as it stands
// and give the changes a person is shown, so a second run publishes nothing: an app the
// catalog holds already is not published again, and a version it has already is as asked.
// CarryOut then sends each plan through a client, or only says what it would do, by the
// rules everything that changes a tenant shares (core/changes).
//
// Graph decides the rest: a package it cannot read, or a version it refuses, is explained,
// not answered. The catalog can take a day or two to list an app just published, so a run
// straight after another may not see it yet, and Graph then refuses the second app with the
// same manifest id.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// SubmittedForReview is what became of a package, beside the words every change shares: it
// went to an administrator to review, and is not published until they approve it.
const SubmittedForReview = "submitted for review"

// Package is an app package to publish: where it is, its bytes, and the AppID, Version and
// Name its manifest gives.
type Package struct {
	Path    string
	Content []byte
	AppID   string
	Version string
	Name    string
	files   *bundle
}

// Findings is what Validate finds in the package, without the store rules: in the bytes
// that are sent, whatever has become of the file since.
func (p Package) Findings() []Finding {
	noted := &report{}
	checkTarget(zipTarget(p.files), noted, false)
	return noted.findings
}

// ReadPackage is the package at path, with what its manifest says of the app: an Input error
// for a file that is not a zip, or holds no readable manifest.json at its root, or one whose
// id is not a GUID or that has no version.
func ReadPackage(path string) (Package, error) {
	path = pathlib.Text(path)
	content, err := readPackageFile(path)
	if err != nil {
		return Package{}, err
	}
	files, err := unpackAt(path, bytes.NewReader(content), int64(len(content)))
	if errors.Is(err, errNotZip) {
		return Package{}, errs.Inputf("%s is not a zip", path).WithHint("give the app package's .zip")
	}
	if err != nil {
		return Package{}, badZip(path, err)
	}
	manifest, err := packageManifest(files)
	if err != nil {
		return Package{}, err
	}
	found := Package{Path: path, Content: content, AppID: textIn(manifest, "id"), Version: textIn(manifest, "version"),
		Name: textIn(objectAt(manifest, "name"), "short"), files: files}
	if !util.IsGUID(found.AppID) {
		return Package{}, errs.Inputf("%s: the manifest's id is not a GUID: %s", path, util.PythonRepr(found.AppID)).
			WithHint("every app in a catalog has a GUID of its own as its id")
	}
	if found.Version == "" {
		return Package{}, errs.Inputf("%s: the manifest gives the app no version", path)
	}
	found.Name = cmp.Or(found.Name, found.AppID)
	return found, nil
}

// readPackageFile is a package's bytes: an Input error for a file bigger than any package
// is.
func readPackageFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, unreadable(path, err)
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxFile+1))
	if err != nil {
		return nil, unreadable(path, err)
	}
	if int64(len(content)) > maxFile {
		return nil, errs.Inputf("%s is too big to publish: more than %d MB", path, maxFile>>20)
	}
	return content, nil
}

// packageManifest is the manifest.json at the root of a zip.
func packageManifest(files *bundle) (value.Object, error) {
	path := files.shown
	if files.tooBig(appManifest) {
		return nil, errs.Inputf("%s: %s is too big to read", path, appManifest)
	}
	if !files.has(appManifest) {
		return nil, errs.Inputf("%s has no %s at its root", path, appManifest).
			WithHint("an app package holds manifest.json beside its icons, in no folder")
	}
	text, isText := textOf(files.data(appManifest))
	if !isText {
		return nil, errs.Inputf("%s: %s is not JSON: it is not UTF-8 text", path, appManifest)
	}
	document, err := jsontext.Loads(text)
	if jsontext.TooDeep(err) {
		return nil, errs.Inputf("%s: %s is nested too deep to read", path, appManifest)
	}
	if err != nil {
		return nil, errs.Inputf("%s: %s is not JSON: %s", path, appManifest, err)
	}
	manifest, isObject := document.(value.Object)
	if !isObject {
		return nil, errs.Inputf("%s: %s is not a JSON object", path, appManifest)
	}
	return manifest, nil
}

// textIn is what object holds for key, as text with no space around it: nothing when it
// holds none.
func textIn(object value.Object, key string) string {
	held := at(object, key)
	if held == nil {
		return ""
	}
	return util.PythonStrip(written(held))
}

// Plan is what publishing one package would change: a new app in the catalog (App nil) or a
// new version of App, published or, with Review, submitted for review. The changes a person
// is shown are the version and the state of the app's latest version. Problem says why the
// package is not published at all.
type Plan struct {
	changes.Plan
	Package Package
	App     *CatalogApp
	Review  bool
}

// Outcome is a plan, and what became of it: to change, changed, submitted for review, as
// asked already, failed, not attempted, or the plan's problem.
type Outcome = changes.Outcome[Plan]

// Publisher is what CarryOut needs of a client: a way to publish a new app, and a new
// version of one.
type Publisher interface {
	Publish(ctx context.Context, content []byte, review bool) (CatalogApp, error)
	Update(ctx context.Context, ref string, content []byte, review bool) (*AppDefinition, error)
}

// wantedState is the state a package sent is in: waiting for review, or published.
func wantedState(review bool) string {
	if review {
		return Submitted
	}
	return Published
}

// PlanNew is what publishing a package as a new app would change, given the apps found in
// the catalog with its manifest's id. One there already is not published again.
func PlanNew(given Package, found []CatalogApp, review bool) Plan {
	planned := Plan{Package: given, Review: review}
	if len(found) > 0 {
		planned.App = &found[0]
		planned.Problem = "in the catalog already as " + found[0].ID + " (a new version goes with --update " + found[0].ID + ")"
		return planned
	}
	if planned.Problem = versionRefused(given); planned.Problem == "" {
		planned.Changes = []changes.Change{{Field: "version", After: given.Version}, {Field: "state", After: wantedState(review)}}
	}
	return planned
}

// PlanUpdate is what publishing a package as a new version of app would change. A version
// the app has published already is as asked; one waiting for review, or rejected, or older
// than the app's latest, is left alone, with why.
func PlanUpdate(given Package, app CatalogApp, review bool) Plan {
	planned := Plan{Package: given, App: &app, Review: review}
	if planned.Problem = cmp.Or(notUpdatable(given, app), versionRefused(given)); planned.Problem != "" {
		return planned
	}
	held := -1
	for index, definition := range app.Definitions {
		if definition.Version == given.Version {
			held = index
		}
	}
	if held >= 0 {
		planned.Problem = heldAlready(app.Definitions[held], review)
		return planned
	}
	latest, read := app.Latest()
	if !read {
		planned.Changes = []changes.Change{{Field: "version", After: given.Version}, {Field: "state", After: wantedState(review)}}
		return planned
	}
	planned.Changes = []changes.Change{{Field: "version", Before: latest.Version, After: given.Version}}
	if latest.State != wantedState(review) {
		planned.Changes = append(planned.Changes, changes.Change{Field: "state", Before: latest.State, After: wantedState(review)})
	}
	return planned
}

// notUpdatable is why a package cannot be a new version of app, or nothing.
func notUpdatable(given Package, app CatalogApp) string {
	if !app.OrganisationOwned() {
		return "a " + cmp.Or(app.DistributionMethod, "store") + " app, which only its publisher updates"
	}
	if !strings.EqualFold(app.ExternalID, given.AppID) {
		return "published from another manifest: the app's manifest id is " + app.ExternalID + ", the package's " + given.AppID
	}
	if latest, read := app.Latest(); read && compareVersions(latest.Version, given.Version) > 0 {
		return "at version " + latest.Version + " in the catalog already, later than the package's " + given.Version
	}
	return ""
}

// versionRefused is why the catalog would refuse the package's version, or nothing.
func versionRefused(given Package) string {
	parts, ofNumbers := versionParts(given.Version)
	if !ofNumbers {
		return "given the version " + util.PythonRepr(given.Version) + ", and the catalog takes only numbers separated by dots, such as 1.2.0"
	}
	if parts[0] == "" {
		return "given the version " + given.Version + ", and the catalog takes none starting with 0"
	}
	return ""
}

// heldAlready is what becomes of a package whose version the app holds already: nothing, as
// asked, when it is published (or waits for the review asked for); else why it is left
// alone.
func heldAlready(held AppDefinition, review bool) string {
	switch {
	case held.State == Published || review && held.State == Submitted:
		return ""
	case held.State == Submitted:
		return "waiting for review of version " + held.Version + " already"
	case held.State == Rejected:
		return "rejected at version " + held.Version + " (a later version can be published)"
	}
	return "at version " + held.Version + " in the catalog already (" + cmp.Or(held.State, "state unknown") + ")"
}

// CarryOut is what became of each plan, in order, and Graph's error that stopped the
// publishing if one did. Nothing is sent unless write, and nothing at all when more packages
// would change than limit, which is the error returned last. A package submitted for review
// is SubmittedForReview rather than changed; after a failure the rest are not attempted.
func CarryOut(ctx context.Context, client Publisher, plans []Plan, write bool, limit int) ([]Outcome, *errs.Error, error) {
	send := func(planned Plan) error {
		var err error
		if planned.App == nil {
			_, err = client.Publish(ctx, planned.Package.Content, planned.Review)
		} else {
			_, err = client.Update(ctx, planned.App.ID, planned.Package.Content, planned.Review)
		}
		return err
	}
	outcomes, stopped, err := changes.CarryOut(plans, send, write, "apps", limit)
	for index, outcome := range outcomes {
		if outcome.Result == changes.Changed && outcome.Plan.Review {
			outcomes[index].Result = SubmittedForReview
		}
	}
	return outcomes, stopped, err
}
