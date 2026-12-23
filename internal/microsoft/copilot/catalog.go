package copilot

// The organisation's app catalog, through Graph: list the apps it holds, and publish an app
// package (a Microsoft 365 Copilot agent is one) or a new version of one.
//
// Graph keeps an app under an id of its own, and the id in the package's manifest as the
// app's externalId. Each version of an app is an app definition, with its publishing state:
// published, submitted (waiting for an administrator's review) or rejected.
//
// Publishing (Publish and Update) is the only thing here that is not reading, and Graph
// takes it only from a signed-in user: it has no application permission for it. A command
// offers it behind an explicit flag, after showing what it would do (publishing.go).
//
// There is no call that reads one app by its id, so App lists the catalog filtered on the
// id. A package with mistakes in its manifest can be answered with an error in a body whose
// status is 200, so every answer to a publish is read for an error as well
// (https://learn.microsoft.com/graph/api/teamsapp-publish).

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// readsCatalog and publishesApps are the permissions that will do, any one of them.
var (
	readsCatalog = []string{"AppCatalog.Submit", "AppCatalog.Read.All", "AppCatalog.ReadWrite.All", "Directory.Read.All",
		"Directory.ReadWrite.All"}
	publishesApps = []string{"AppCatalog.Submit", "AppCatalog.ReadWrite.All", "Directory.ReadWrite.All"}
)

// Requirements are what the app catalog commands need from a Graph token.
//
// Listing the catalog takes any of the permissions, an application's included. Publishing
// an app, or a new version of one, is delegated only: Graph has no application permission
// for it, so a profile that signs in as an app is refused before anything is sent.
// AppCatalog.Submit only submits an app for review (--review); publishing it outright needs
// AppCatalog.ReadWrite.All, and a new version of an app also needs the Teams Service
// Administrator role or higher. The Azure CLI's Graph token carries none of them unless an
// admin has consented them for the Azure CLI's app; otherwise use an interactive or
// device-code profile whose app has them.
var Requirements = []microsoft.Requirement{
	{Feature: "copilot apps", Resource: "graph", AllOf: [][]string{readsCatalog}},
	{Feature: "copilot apps publish", Resource: "graph", AllOf: [][]string{publishesApps}},
}

const (
	catalogPath = "/v1.0/appCatalogs/teamsApps"
	// organisationMethod is how Graph says an app was given out by the organisation itself.
	organisationMethod = "organization"
)

// The state of a version of an app.
const (
	Published = "published"
	Submitted = "submitted"
	Rejected  = "rejected"
)

// AppIDHint is what to give for an app.
const AppIDHint = "give the id apps list shows, or the id in the package's manifest"

// PublishHint is what a refused publish needs.
const PublishHint = "publishing needs a delegated Graph token with AppCatalog.ReadWrite.All, or AppCatalog.Submit to submit " +
	"for review only (--review), and updating an app needs the Teams Service Administrator role or higher"

// catalogRefusals is what Graph says when it refuses a package, and what to do about each.
var catalogRefusals = []struct{ marker, hint string }{
	{"VersionHasMajorLessThan1", "the catalog takes no version starting with 0: give the app 1.0.0 or later in its manifest.json"},
	{"VersionContainsOnlyNumbersDotSeparated", "the catalog takes versions of numbers separated by dots only, such as 1.2.0"},
	{"UnableToParseTeamsAppManifest", "the catalog could not read the package's manifest: check it with copilot validate"},
}

// AppDefinition is one version of an app in the catalog, and how far it got: published,
// submitted for review, or rejected.
type AppDefinition struct {
	ID               string
	TeamsAppID       string
	Name             string
	Version          string
	State            string
	ShortDescription string
	Changed          time.Time
}

func definitionFrom(data fields.Object) AppDefinition {
	return AppDefinition{
		ID: fields.Text(data, "id"), TeamsAppID: fields.Text(data, "teamsAppId"), Name: fields.Text(data, "displayName"),
		Version: fields.Text(data, "version"), State: fields.Text(data, "publishingState"),
		ShortDescription: fields.Text(data, "shortDescription"), Changed: fields.When(data, "lastModifiedDateTime"),
	}
}

// CatalogApp is an app in the catalog: Graph's ID for it, the id its manifest gives
// (ExternalID), how it was given out ("organization" for the organisation's own), and its
// versions, oldest first.
type CatalogApp struct {
	ID                 string
	ExternalID         string
	Name               string
	DistributionMethod string
	Definitions        []AppDefinition
}

func appFrom(data fields.Object) CatalogApp {
	app := CatalogApp{
		ID: fields.Text(data, "id"), ExternalID: fields.Text(data, "externalId"), Name: fields.Text(data, "displayName"),
		DistributionMethod: fields.Text(data, "distributionMethod"), Definitions: []AppDefinition{},
	}
	for _, item := range fields.Items(data["appDefinitions"]) {
		app.Definitions = append(app.Definitions, definitionFrom(fields.Map(item)))
	}
	slices.SortStableFunc(app.Definitions, func(one, other AppDefinition) int { return compareVersions(one.Version, other.Version) })
	return app
}

// Latest is the app's latest version, whatever its state, and whether any was read.
func (a CatalogApp) Latest() (AppDefinition, bool) {
	if len(a.Definitions) == 0 {
		return AppDefinition{}, false
	}
	return a.Definitions[len(a.Definitions)-1], true
}

// OrganisationOwned reports whether the app is the organisation's own, which only it can
// update. Graph writes the value both organization and Organization.
func (a CatalogApp) OrganisationOwned() bool {
	return strings.EqualFold(a.DistributionMethod, organisationMethod)
}

// versionParts is a version of numbers separated by dots, each without its leading zeros;
// false for one that is not written so (the catalog takes no other).
func versionParts(version string) ([]string, bool) {
	parts := strings.Split(util.PythonStrip(version), ".")
	for index, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return nil, false
		}
		parts[index] = strings.TrimLeft(part, "0")
	}
	return parts, true
}

// compareVersions puts versions in order, number by number: one that is not written as
// numbers comes before all that are.
func compareVersions(one, other string) int {
	first, _ := versionParts(one)
	second, _ := versionParts(other)
	return slices.CompareFunc(first, second, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
}

// Client is the organisation's app catalog.
type Client struct {
	api *httpx.Client
}

// New is a client for a tenant.
func New(api microsoft.API) (*Client, error) {
	client, err := api.Graph("App catalog (Microsoft Graph)")
	if err != nil {
		return nil, err
	}
	return &Client{api: client}, nil
}

// Apps is the organisation's own apps, each with its versions.
func (c *Client) Apps(ctx context.Context) ([]CatalogApp, error) {
	return c.filtered(ctx, "distributionMethod eq "+util.ODataString(organisationMethod))
}

// App is the app with Graph's id ref, or else the one whose manifest's id it is: a NotFound
// error when there is neither, and an Ambiguous error for a manifest id more than one app
// gives.
func (c *Client) App(ctx context.Context, ref string) (CatalogApp, error) {
	wanted, err := appID(ref, "an app id")
	if err != nil {
		return CatalogApp{}, err
	}
	found, err := c.filtered(ctx, "id eq "+util.ODataString(wanted))
	if err == nil && len(found) == 0 {
		found, err = c.ByExternalID(ctx, ref)
		if len(found) > 1 {
			ids := make([]string, len(found))
			for index, app := range found {
				ids[index] = app.ID
			}
			return CatalogApp{}, errs.Ambiguousf("%d apps in the catalog give the manifest id %s: %s", len(found), wanted, strings.Join(ids, ", ")).
				WithHint("give the one meant by the id apps list shows")
		}
	}
	if err != nil {
		return CatalogApp{}, err
	}
	if len(found) == 0 {
		return CatalogApp{}, errs.NotFoundf("no app in the catalog has the id %s", wanted).WithHint(AppIDHint)
	}
	return found[0], nil
}

// ByExternalID is the apps whose manifest gives an id: none, or the one that was published
// from it. The id is sent as it is written (once it is known to be a GUID), since the
// catalog keeps a manifest's id as the manifest wrote it.
func (c *Client) ByExternalID(ctx context.Context, externalID string) ([]CatalogApp, error) {
	if _, err := appID(externalID, "a manifest id"); err != nil {
		return nil, err
	}
	return c.filtered(ctx, "externalId eq "+util.ODataString(strings.TrimSpace(externalID)))
}

func appID(ref, what string) (string, error) {
	wanted, err := util.RequireGUID(ref, what)
	if err != nil {
		return "", errs.As(err).WithHint(AppIDHint)
	}
	return wanted, nil
}

func (c *Client) filtered(ctx context.Context, query string) ([]CatalogApp, error) {
	params := url.Values{"$filter": {query}, "$expand": {"appDefinitions"}}
	items, err := httpx.Collect(c.api.All(ctx, catalogPath, params, ""))
	if err != nil {
		return nil, err
	}
	found := make([]CatalogApp, len(items))
	for index, item := range items {
		found[index] = appFrom(item)
	}
	return found, nil
}

// Publish publishes a package (a zip) as a new app, or with review submits it for an
// administrator to review, and is the app the catalog made.
func (c *Client) Publish(ctx context.Context, content []byte, review bool) (CatalogApp, error) {
	made, err := c.sent(ctx, catalogPath, content, review)
	if err != nil {
		return CatalogApp{}, err
	}
	return appFrom(made), nil
}

// Update publishes a package as a new version of the app with Graph's id ref, or with review
// submits it for review. It is the new version's definition, when Graph answers with one (it
// does for a review, and answers a direct publish with nothing).
func (c *Client) Update(ctx context.Context, ref string, content []byte, review bool) (*AppDefinition, error) {
	wanted, err := appID(ref, "an app id")
	if err != nil {
		return nil, err
	}
	made, err := c.sent(ctx, catalogPath+"/"+wanted+"/appDefinitions", content, review)
	if err != nil || len(made) == 0 {
		return nil, err
	}
	definition := definitionFrom(made)
	return &definition, nil
}

// sendingRate is the slowest a package is waited for, in bytes a second.
const sendingRate = 64 << 10

// sent is Graph's answer to a package. An app published twice is two apps (or a refusal),
// so it is never sent again after a timeout or a 5xx.
func (c *Client) sent(ctx context.Context, path string, content []byte, review bool) (fields.Object, error) {
	call := httpx.Call{Headers: map[string]string{"Content-Type": "application/zip"}, Content: content, AllowEmpty: true, Once: true,
		Timeout: 30*time.Second + time.Duration(len(content)/sendingRate)*time.Second}
	if review {
		call.Params = url.Values{"requiresReview": {"true"}}
	}
	answer, err := c.api.Do(ctx, http.MethodPost, path, call)
	if err != nil {
		return nil, explained(err)
	}
	if _, refused := answer["error"]; refused {
		return nil, explained(refusal(c.api.Name(), answer))
	}
	return answer, nil
}

// refusal is the error an answer holds in its body, with the problems Graph found in the
// package one after another.
func refusal(name string, answer fields.Object) *errs.Error {
	failure := fields.Map(answer["error"])
	inner := fields.Map(failure["innerError"])
	problems := []string{}
	for _, item := range fields.Items(inner["details"]) {
		detail := fields.Map(item)
		problem := cmp.Or(fields.Text(detail, "target"), "manifest") + ": " + fields.Text(detail, "message")
		if code := fields.Text(detail, "code"); code != "" {
			problem += " (" + code + ")"
		}
		problems = append(problems, problem)
	}
	refused := errs.APIf("%s: %s", name, cmp.Or(strings.Join(problems, "; "), fields.Text(failure, "message"), "the package was refused"))
	refused.Code = cmp.Or(fields.Text(inner, "code"), fields.Text(failure, "code"))
	return refused
}

// explained is err with what to do about it, when what Graph said is one this knows.
func explained(err error) error {
	failure := errs.As(err)
	if failure == nil || failure.Kind != errs.API {
		return err
	}
	said := strings.ToLower(failure.Code + " " + failure.Message)
	for _, known := range catalogRefusals {
		if strings.Contains(said, strings.ToLower(known.marker)) {
			return hinted(*failure, known.hint)
		}
	}
	if failure.Status == http.StatusUnauthorized || failure.Status == http.StatusForbidden {
		return hinted(*failure, PublishHint)
	}
	return err
}

func hinted(failure errs.Error, hint string) *errs.Error {
	failure.Hint = hint
	return &failure
}
