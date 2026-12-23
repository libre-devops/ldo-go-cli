package copilotfake

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

// AppsPath is where Graph keeps an organisation's app catalog, and CatalogID the catalog's
// own id for the app whose manifest gives AppID.
const (
	AppsPath  = "/v1.0/appCatalogs/teamsApps"
	CatalogID = "aaaaaaaa-0000-0000-0000-000000000001"
)

// Version is one version of an app in the catalog, and its state there.
type Version struct{ Version, State string }

// App is an app of the organisation's own, as Graph has it: the one published from
// Manifest, with its versions in the order given.
func App(id string, versions ...Version) map[string]any {
	definitions := make([]any, len(versions))
	for index, version := range versions {
		definitions[index] = map[string]any{"id": "def-" + version.Version, "teamsAppId": id, "displayName": "Hunt Author",
			"version": version.Version, "publishingState": version.State, "shortDescription": "Writes hunting queries",
			"lastModifiedDateTime": "2026-09-20T10:00:00Z"}
	}
	return map[string]any{"id": id, "externalId": AppID, "displayName": "Hunt Author", "distributionMethod": "Organization",
		"appDefinitions": definitions}
}

// Sent is a package sent to the catalog: where, whether for review, and what.
type Sent struct {
	Path, Query, ContentType, Body string
}

// Catalog is an organisation's app catalog: it answers what the commands read, and keeps
// what they send. Answer, when set, is what a package sent is answered with.
type Catalog struct {
	t      testing.TB
	Apps   []map[string]any
	Sent   []Sent
	Answer *httpfake.Reply
}

// NewCatalog is a catalog holding apps.
func NewCatalog(t testing.TB, apps ...map[string]any) *Catalog { return &Catalog{t: t, Apps: apps} }

// Handler answers a request.
func (c *Catalog) Handler(request *http.Request) httpfake.Reply {
	query := request.URL.Query()
	if request.Method == http.MethodPost {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			c.t.Error(err)
		}
		c.Sent = append(c.Sent, Sent{request.URL.Path, request.URL.RawQuery, request.Header.Get("Content-Type"), string(body)})
		switch {
		case c.Answer != nil:
			return *c.Answer
		case request.URL.Path == AppsPath:
			return httpfake.Status(http.StatusCreated, map[string]any{"id": CatalogID, "externalId": AppID, "displayName": "Hunt Author"})
		}
		return httpfake.Status(http.StatusNoContent, nil)
	}
	if request.URL.Path != AppsPath || request.URL.Host != "graph.microsoft.com" || query.Get("$expand") != "appDefinitions" {
		c.t.Errorf("asked for %s", request.URL)
	}
	found := []any{}
	for _, app := range c.Apps {
		if matches(app, query.Get("$filter")) {
			found = append(found, app)
		}
	}
	return httpfake.JSON(map[string]any{"value": found})
}

// matches reports whether an app is one a filter asks for: by the catalog's id, by its
// manifest's, or by how it was given out.
func matches(app map[string]any, filter string) bool {
	key, wanted, _ := strings.Cut(filter, " eq ")
	held, _ := app[key].(string)
	return strings.EqualFold("'"+held+"'", wanted)
}
