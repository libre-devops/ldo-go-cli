package copilot

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestTheVersionsShippedRunOldestFirst(t *testing.T) {
	manifests := []string{}
	for minor := 19; minor <= 31; minor++ {
		manifests = append(manifests, fmt.Sprintf("1.%d", minor))
	}
	for kind, want := range map[string][]string{
		AppManifestSchema: manifests, DeclarativeAgentSchema: {"1.6", "1.7", "1.8", "1.9"}, APIPluginSchema: {"2.1", "2.2", "2.3", "2.4"},
	} {
		if got := SchemaVersions(kind); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", kind, got, want)
		}
	}
	if versionOrder("1.9")[1] != 9 || slices.Compare(versionOrder("1.9"), versionOrder("1.10")) >= 0 {
		t.Error("1.9 comes before 1.10")
	}
}

// The files are the ones Microsoft published: each is what the index says was downloaded,
// byte for byte, and none is there that the index does not name.
func TestTheSchemasShippedAreThoseDownloaded(t *testing.T) {
	indexed := []string{schemaIndex}
	for _, kind := range SchemaKinds {
		for _, entry := range ShippedSchemas(kind) {
			indexed = append(indexed, entry.File)
			if entry.File != entry.Kind+"-"+entry.Version+".json" || entry.Read == "" ||
				!strings.HasPrefix(entry.URL, "https://developer.microsoft.com/json-schemas/") || !strings.Contains(entry.URL, "v"+entry.Version) {
				t.Errorf("the index says %+v", entry)
			}
			sum := sha256.Sum256(schemaFile(entry.File))
			if hex.EncodeToString(sum[:]) != entry.SHA256 {
				t.Errorf("%s is not what was downloaded on %s", entry.File, entry.Read)
			}
		}
	}
	files, err := schemaFiles.ReadDir(strings.TrimSuffix(schemaFolder, "/"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !slices.Contains(indexed, file.Name()) {
			t.Errorf("%s is not indexed", file.Name())
		}
	}
	if len(files) != len(indexed) {
		t.Errorf("%d files, %d indexed", len(files), len(indexed))
	}
}

func TestEverySchemaShippedCanBeRead(t *testing.T) {
	for _, kind := range SchemaKinds {
		for _, version := range SchemaVersions(kind) {
			schema, err := Schema(kind, version)
			if err != nil {
				t.Errorf("%s %s: %v", kind, version, err)
				continue
			}
			if len(schema.Check("not a map")) == 0 {
				t.Errorf("%s %s takes text", kind, version)
			}
			if again, _ := Schema(kind, version); again != schema {
				t.Errorf("%s %s was read twice", kind, version)
			}
		}
	}
	if _, err := Schema(AppManifestSchema, "1.18"); err == nil || err.Error() != "no app-manifest schema 1.18 is shipped" {
		t.Errorf("a version not shipped: %v", err)
	}
}

func TestAMisspeltKeyInAnAgentIsToldAsDraft7ReadsIt(t *testing.T) {
	schema, err := Schema(DeclarativeAgentSchema, "1.9")
	if err != nil {
		t.Fatal(err)
	}
	rules := []string{}
	for _, problem := range schema.Check(read(t, `{"version": "v1.7", "name": "x", "description": "y", "capabilitiez": []}`)) {
		rules = append(rules, problem.Rule)
	}
	if !slices.Contains(rules, "schema-const") || !slices.Contains(rules, "schema-unknown-key") {
		t.Errorf("found %v", rules)
	}
}
