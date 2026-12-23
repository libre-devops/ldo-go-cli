package copilot

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

const (
	appOne     = copilotfake.CatalogID
	appTwo     = "aaaaaaaa-0000-0000-0000-000000000002"
	manifestID = copilotfake.AppID
	package_   = "PK\x03\x04 a package"
)

func catalogOf(t *testing.T, handler httpfake.Handler) (*Client, *httpfake.Transport) {
	t.Helper()
	client, transport := httpfake.Client(handler)
	made, err := New(microsoft.API{Tokens: &tokenfake.Provider{}, TenantID: "11111111-1111-1111-1111-111111111111", Cloud: microsoft.Public, HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	return made, transport
}

func versions(app CatalogApp) []string {
	found := []string{}
	for _, one := range app.Definitions {
		found = append(found, one.Version)
	}
	return found
}

func TestAppsAreTheOrganisationsOwnWithTheirVersionsOldestFirst(t *testing.T) {
	store := copilotfake.App(appTwo)
	store["distributionMethod"] = "store"
	client, transport := catalogOf(t, copilotfake.NewCatalog(t, store, copilotfake.App(appOne,
		copilotfake.Version{Version: "1.10.0", State: Published}, copilotfake.Version{Version: "beta"}, copilotfake.Version{Version: "1.2.0"}, copilotfake.Version{Version: "1.2"})).Handler)
	found, err := client.Apps(context.Background())
	if err != nil || len(found) != 1 {
		t.Fatalf("found %+v, %v", found, err)
	}
	if query := transport.Seen()[0].URL.Query(); query.Get("$filter") != "distributionMethod eq 'organization'" {
		t.Errorf("asked %v", query)
	}
	if got := versions(found[0]); !reflect.DeepEqual(got, []string{"beta", "1.2", "1.2.0", "1.10.0"}) {
		t.Errorf("versions %v", got)
	}
	latest, read := found[0].Latest()
	if !read || latest.Version != "1.10.0" || latest.State != Published || latest.Changed.Year() != 2026 || !found[0].OrganisationOwned() {
		t.Errorf("latest %+v", latest)
	}
	bare := appFrom(map[string]any{"id": appOne, "distributionMethod": "store"})
	if _, read := bare.Latest(); read || bare.OrganisationOwned() {
		t.Errorf("an app without definitions: %+v", bare)
	}
}

func TestOneAppByItsCatalogIDOrElseItsManifestID(t *testing.T) {
	client, transport := catalogOf(t, copilotfake.NewCatalog(t, copilotfake.App(appOne)).Handler)
	for ref, asked := range map[string]int{strings.ToUpper(appOne): 1, manifestID: 2} {
		before := len(transport.Seen())
		found, err := client.App(context.Background(), ref)
		if err != nil || found.ID != appOne || len(transport.Seen())-before != asked {
			t.Errorf("%s: %+v, %v after %d requests", ref, found, err, len(transport.Seen())-before)
		}
	}
	if _, err := client.App(context.Background(), appTwo); !errs.Is(err, errs.NotFound) || err.Error() != "no app in the catalog has the id "+appTwo || errs.HintOf(err) != AppIDHint {
		t.Errorf("another: %v", err)
	}
	client, _ = catalogOf(t, copilotfake.NewCatalog(t, copilotfake.App(appOne), copilotfake.App(appTwo)).Handler)
	want := "2 apps in the catalog give the manifest id " + manifestID + ": " + appOne + ", " + appTwo
	if _, err := client.App(context.Background(), manifestID); !errs.Is(err, errs.Ambiguous) || err.Error() != want {
		t.Errorf("two: %v", err)
	}
	client, _ = catalogOf(t, httpfake.Routes(httpfake.Route{Match: "GET " + copilotfake.AppsPath, Reply: httpfake.GraphError(403, "Forbidden", "No")}))
	if _, err := client.App(context.Background(), manifestID); !errs.Is(err, errs.API) {
		t.Errorf("refused: %v", err)
	}
}

func TestAnIDThatIsNotAGUIDIsRefusedBeforeAnythingIsSent(t *testing.T) {
	client, transport := catalogOf(t, httpfake.Routes())
	_, one := client.App(context.Background(), "x' or id ne '")
	_, two := client.ByExternalID(context.Background(), "../apps")
	_, three := client.Update(context.Background(), "../apps", []byte(package_), false)
	for want, err := range map[string]error{"not an app id: ": one, "not a manifest id: ": two, "not an app id: \"..": three} {
		if !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), want) || errs.HintOf(err) != AppIDHint {
			t.Errorf("%s: %v", want, err)
		}
	}
	if len(transport.Seen()) > 0 {
		t.Error("something was sent")
	}
}

func TestPublishSendsTheZipAsItIs(t *testing.T) {
	catalog := copilotfake.NewCatalog(t)
	client, _ := catalogOf(t, catalog.Handler)
	made, err := client.Publish(context.Background(), []byte(package_), false)
	if err != nil || made.ID != appOne || made.ExternalID != manifestID {
		t.Errorf("made %+v, %v", made, err)
	}
	if _, err := client.Publish(context.Background(), []byte(package_), true); err != nil {
		t.Error(err)
	}
	updated, err := client.Update(context.Background(), strings.ToUpper(appOne), []byte(package_), false)
	if updated != nil || err != nil {
		t.Errorf("updated %+v, %v", updated, err)
	}
	catalog.Answer = &httpfake.Reply{Status: http.StatusCreated, Body: map[string]any{"version": "1.1.0", "publishingState": Submitted}}
	if updated, err = client.Update(context.Background(), appOne, []byte(package_), true); err != nil || updated == nil || updated.State != Submitted {
		t.Errorf("updated for review %+v, %v", updated, err)
	}
	const zip, path = "application/zip", copilotfake.AppsPath
	want := []copilotfake.Sent{{Path: path, ContentType: zip, Body: package_}, {Path: path, Query: "requiresReview=true", ContentType: zip, Body: package_},
		{Path: path + "/" + appOne + "/appDefinitions", ContentType: zip, Body: package_},
		{Path: path + "/" + appOne + "/appDefinitions", Query: "requiresReview=true", ContentType: zip, Body: package_}}
	if !reflect.DeepEqual(catalog.Sent, want) {
		t.Errorf("sent %+v", catalog.Sent)
	}
}

func TestAPackageIsSentOnceWhateverTheAnswer(t *testing.T) {
	catalog := copilotfake.NewCatalog(t)
	client, _ := catalogOf(t, catalog.Handler)
	for _, answer := range []httpfake.Reply{httpfake.Status(503, map[string]any{"error": map[string]any{"code": "Busy"}}), {Err: context.DeadlineExceeded}} {
		catalog.Sent, catalog.Answer = nil, &answer
		if _, err := client.Publish(context.Background(), []byte(package_), false); !errs.Is(err, errs.API) {
			t.Errorf("answered %+v: %v", answer, err)
		}
		if _, err := client.Update(context.Background(), appOne, []byte(package_), false); !errs.Is(err, errs.API) {
			t.Errorf("answered %+v: %v", answer, err)
		}
		if len(catalog.Sent) != 2 {
			t.Errorf("answered %+v: sent %d times", answer, len(catalog.Sent))
		}
	}
}

func TestWhatGraphRefusesIsExplained(t *testing.T) {
	details := []any{map[string]any{"code": "VersionHasMajorLessThan1", "message": "App version shouldn't start with '0'", "target": "version"},
		map[string]any{"message": "Short name is too long", "target": "name.short"}, map[string]any{"message": "Odd"}}
	refused := httpfake.JSON(map[string]any{"error": map[string]any{"code": "BadRequest", "message": "Bad request",
		"innerError": map[string]any{"code": "UnableToParseTeamsAppManifest", "details": details}}})
	const name = "App catalog (Microsoft Graph): "
	for said, tc := range map[string]struct {
		answer     httpfake.Reply
		code, hint string
		status     int
	}{
		name + "version: App version shouldn't start with '0' (VersionHasMajorLessThan1); name.short: Short name is too long; manifest: Odd": {
			refused, "UnableToParseTeamsAppManifest", "1.0.0 or later", 0},
		name + "No":                      {httpfake.JSON(map[string]any{"error": map[string]any{"message": "No"}}), "", "", 0},
		name + "the package was refused": {httpfake.JSON(map[string]any{"error": nil}), "", "", 0},
		"Unable":                         {httpfake.GraphError(400, "UnableToParseTeamsAppManifest", "Unable"), "UnableToParseTeamsAppManifest", "copilot validate", 400},
		"Go away":                        {httpfake.GraphError(403, "Forbidden", "Go away"), "Forbidden", PublishHint, 403},
		"There":                          {httpfake.GraphError(409, "Conflict", "There"), "Conflict", "", 409},
	} {
		catalog := copilotfake.NewCatalog(t)
		catalog.Answer = &tc.answer
		client, _ := catalogOf(t, catalog.Handler)
		_, err := client.Publish(context.Background(), []byte(package_), false)
		failure := errs.As(err)
		if failure == nil || !strings.HasSuffix(failure.Message, said) || failure.Code != tc.code || failure.Status != tc.status ||
			!strings.Contains(failure.Hint, tc.hint) || tc.status == 409 && failure.Hint == PublishHint {
			t.Errorf("%s: %+v", said, failure)
		}
	}
}

func TestAVersionComparesAsNumbersWhenItIsWrittenAsThem(t *testing.T) {
	ordered := []string{"1.0.0-beta", "0.9", "1", "1.0.0", "1.2.0", " 01.10 ", "10.0", "99999999999999999999.0"}
	for index, one := range ordered[1:] {
		if compareVersions(ordered[index], one) >= 0 || compareVersions(one, ordered[index]) <= 0 {
			t.Errorf("%q comes before %q", ordered[index], one)
		}
	}
	for version, ofNumbers := range map[string]bool{"1.2.0": true, " 10.0 ": true, "1.0.0-beta": false, "1..0": false, "": false, "\u0661.0": false} {
		if _, got := versionParts(version); got != ofNumbers {
			t.Errorf("%q is of numbers: %t", version, got)
		}
	}
}
