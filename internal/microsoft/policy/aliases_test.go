package policy

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/armfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/policyfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

func TestAProviderGivesItsTypesCapabilitiesAndAliases(t *testing.T) {
	found := FromProvider(policyfake.StorageProvider(), nil)
	if len(found) != 2 || found[0].Name != storageType || found[1].Name != storageType+"/blobServices" {
		t.Fatalf("types: %v", found)
	}
	accounts := found[0]
	if !accounts.Indexed() || !accounts.SupportsTags() || !accounts.SupportsLocation() || found[1].Indexed() {
		t.Error("capabilities")
	}
	aliases := accounts.Aliases()
	if len(aliases) != 3 {
		t.Fatalf("aliases: %v", aliases)
	}
	tls := aliases[0]
	if tls.Path != "properties.minimumTlsVersion" || !tls.Modifiable || tls.ResourceType != storageType || tls.IsArrayMember() {
		t.Errorf("TLS: %+v", tls)
	}
	if aliases[1].Modifiable || !aliases[1].IsArrayMember() {
		t.Errorf("IP values: %+v", aliases[1])
	}
	// No defaultPath: the newest API version's path.
	if aliases[2].Path != "sku.name" {
		t.Errorf("sku: %+v", aliases[2])
	}
}

func TestAProviderGivesOnlyTheTypesWanted(t *testing.T) {
	found := FromProvider(policyfake.StorageProvider(), []string{storageType + "/BLOBSERVICES"})
	if len(found) != 1 || found[0].Name != storageType+"/blobServices" {
		t.Errorf("types: %v", found)
	}
}

func TestAnAliasWithNoPathAtAllIsLeftOut(t *testing.T) {
	provider := map[string]any{"namespace": "Microsoft.Test", "resourceTypes": []any{
		map[string]any{"resourceType": "things", "aliases": []any{map[string]any{"name": "Microsoft.Test/things/a"}}},
	}}
	if found := FromProvider(provider, nil); len(found[0].Aliases()) != 0 {
		t.Errorf("aliases: %v", found[0].Aliases())
	}
}

func TestACatalogueSavedReadsBackTheSame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deep", "aliases.json")
	original := NewCatalogue("", FromProvider(policyfake.StorageProvider(), nil)...)
	if err := WriteCatalogue(path, original); err != nil {
		t.Fatal(err)
	}
	read, err := ReadCatalogue(path)
	if err != nil {
		t.Fatal(err)
	}
	if compactJSON(read.JSON()) != compactJSON(original.JSON()) || read.Source != path || read.Len() != 2 {
		t.Errorf("read back: %s", compactJSON(read.JSON()))
	}
	if alias, ok := read.Alias(strings.ToUpper(policyfake.TLS)); !ok || !alias.Modifiable {
		t.Errorf("the TLS alias: %+v", alias)
	}
	if !read.ResourceType(strings.ToLower(storageType)).Indexed() {
		t.Error("indexed")
	}
	text, _ := os.ReadFile(path)
	written, _ := jsontext.Loads(string(text))
	types, _ := get(written, "resourceTypes").(object)
	if strings.Join(types.Keys(), ",") != storageType+","+storageType+"/blobServices" {
		t.Errorf("written: %s", text)
	}
	if strings.Contains(string(text), `"modifiable": false`) {
		t.Error("modifiable is written only when it is true")
	}
}

func TestMergingReplacesTheTypesGivenAndKeepsTheRest(t *testing.T) {
	merged := sharedCatalogue(t).Merged(NewCatalogue("", NewResourceType(storageType, nil)))
	if merged.ResourceType(storageType).Indexed() || merged.ResourceType(nsgType) == nil {
		t.Error("merged")
	}
}

func TestAFileThatIsNotOneOfAliasesIsRefused(t *testing.T) {
	for content, message := range map[string]string{
		"not json":                              "is not JSON",
		`{"resourceTypes": []}`:                 "is not a file of aliases",
		`{"version": 9, "resourceTypes": {}}`:   "is version 9 of the aliases file",
		`{"version": 1.5, "resourceTypes": {}}`: "is version 1.5 of the aliases file",
	} {
		path := filepath.Join(t.TempDir(), "aliases.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := ReadCatalogue(path)
		inputError(t, err, message)
	}
	_, err := ReadCatalogue(filepath.Join(t.TempDir(), "missing.json"))
	inputError(t, err, "cannot read")
	_, err = CatalogueFromJSON([]any{}, "")
	inputError(t, err, "the aliases is not a file of aliases")
	if !strings.Contains(errs.HintOf(err), "azure policy aliases TYPE --save aliases.json") {
		t.Errorf("hint: %s", errs.HintOf(err))
	}
}

func TestWritingWhereNothingCanBeWrittenIsAnInputError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	inputError(t, WriteCatalogue(filepath.Join(blocker, "aliases.json"), NewCatalogue("")), "cannot make the folder")
	inputError(t, WriteCatalogue(filepath.Dir(blocker), NewCatalogue("")), "cannot write")
}

func TestHintsNameTheCommandThatFetchesAliases(t *testing.T) {
	hint := MissingHint(storageType+"/x", "tests/aliases.json")
	if !strings.Contains(hint, "azure policy aliases Microsoft.Storage --save tests/aliases.json") {
		t.Errorf("hint: %s", hint)
	}
	if !strings.Contains(MissingHint("Microsoft.Storage", ""), "--save aliases.json") {
		t.Error("the default file")
	}
	if _, ok := namespaceOf("tags"); ok {
		t.Error("tags has no namespace")
	}
	if namespace, _ := namespaceOf("Microsoft.Storage/x"); namespace != "Microsoft.Storage" {
		t.Errorf("namespace: %s", namespace)
	}
}

// client is a providers client on handler.
func client(t *testing.T, handler httpfake.Handler) (*Client, *httpfake.Transport) {
	t.Helper()
	httpClient, transport := httpfake.Client(handler)
	built, err := New(microsoft.API{Tokens: &tokenfake.Provider{}, TenantID: armfake.Tenant, Cloud: microsoft.Public,
		HTTPClient: httpClient})
	if err != nil {
		t.Fatal(err)
	}
	return built, transport
}

func TestAliasesAreReadAtTheTenantWithTheirTypesExpanded(t *testing.T) {
	policy, transport := client(t, func(*http.Request) httpfake.Reply { return httpfake.JSON(policyfake.StorageProvider()) })
	found, err := policy.Aliases(context.Background(), []string{storageType})
	if err != nil {
		t.Fatal(err)
	}
	seen := transport.Seen()[0].URL
	if seen.Path != "/providers/Microsoft.Storage" || seen.Query().Get("api-version") != "2021-04-01" ||
		seen.Query().Get("$expand") != "resourceTypes/aliases" {
		t.Errorf("request: %s", seen)
	}
	if found.Len() != 1 || found.ResourceType(storageType) == nil {
		t.Errorf("types: %v", found.Types())
	}
	if _, ok := found.Alias(policyfake.TLS); !ok {
		t.Error("the TLS alias")
	}
}

func TestANamespaceGivesAllItsTypesAndIsReadOnce(t *testing.T) {
	policy, transport := client(t, func(*http.Request) httpfake.Reply { return httpfake.JSON(policyfake.StorageProvider()) })
	found, err := policy.Aliases(context.Background(), []string{"Microsoft.Storage", storageType + "/blobServices"})
	if err != nil || found.Len() != 2 || len(transport.Seen()) != 1 {
		t.Errorf("%v %v %d", found, err, len(transport.Seen()))
	}
}

func TestATypeTheProviderLacksIsNotFound(t *testing.T) {
	policy, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.JSON(policyfake.StorageProvider()) })
	_, err := policy.Aliases(context.Background(), []string{"Microsoft.Storage/nonsense"})
	if !errs.Is(err, errs.NotFound) || !strings.Contains(err.Error(), "no resource type Microsoft.Storage/nonsense") {
		t.Errorf("%v", err)
	}
	_, err = policy.Aliases(context.Background(), []string{"storage"})
	inputError(t, err, "is not a resource type or a provider namespace")
}

func TestAProviderThatDoesNotExistIsNotFound(t *testing.T) {
	policy, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.Status(404, map[string]any{"error": map[string]any{"code": "InvalidResourceNamespace"}})
	})
	_, err := policy.Provider(context.Background(), "Microsoft.Nonsense")
	if !errs.Is(err, errs.NotFound) || !strings.Contains(err.Error(), "no resource provider Microsoft.Nonsense") {
		t.Errorf("%v", err)
	}
	_, err = policy.Aliases(context.Background(), []string{"Microsoft.Nonsense"})
	if !errs.Is(err, errs.NotFound) {
		t.Errorf("%v", err)
	}
}

func TestOtherErrorsAreRaisedAsTheyAre(t *testing.T) {
	policy, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.Status(400, map[string]any{"error": map[string]any{"code": "Boom"}})
	})
	if _, err := policy.Provider(context.Background(), "Microsoft.Storage"); !errs.Is(err, errs.API) {
		t.Errorf("%v", err)
	}
}

func TestNamesThatAreNotTypesAreRefusedBeforeAnyRequest(t *testing.T) {
	for _, name := range []string{"storage", "Microsoft.Storage/../x", "Microsoft.Storage/a b", "Microsoft.Storage\n"} {
		_, _, err := SplitType(name)
		inputError(t, err, "is not a resource type or a provider namespace")
	}
	namespace, rest, err := SplitType("Microsoft.Network/virtualNetworks/subnets")
	if err != nil || namespace != "Microsoft.Network" || rest != "virtualNetworks/subnets" {
		t.Errorf("%s %s %v", namespace, rest, err)
	}
	if namespace, rest, _ := SplitType("Microsoft.Network"); namespace != "Microsoft.Network" || rest != "" {
		t.Errorf("%s %s", namespace, rest)
	}
}
