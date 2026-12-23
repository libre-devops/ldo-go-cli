package copilot

// Microsoft's schemas for Microsoft 365 Copilot app packages, built into the binary.
//
// The app manifest (manifest.json, 1.19 to 1.31), the declarative agent (1.6 to 1.9) and
// the API plugin (2.1 to 2.4), as Microsoft publishes them at developer.microsoft.com: the
// Python ldo's files byte for byte, with the index.json its scripts/copilot_schemas.py
// writes, which says where each came from, when, and its SHA-256. Nothing is fetched at
// run time.
//
// They declare JSON Schema draft 4 but use const and propertyNames, which came later: a
// draft 4 validator lets a wrong version, an unknown capability and a misspelt key
// through. core/jsonschema reads them as draft 7, which checks both.

import (
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// The kinds of schema shipped.
const (
	AppManifestSchema      = "app-manifest"
	DeclarativeAgentSchema = "declarative-agent"
	APIPluginSchema        = "api-plugin"
)

// SchemaKinds are the kinds of schema shipped.
var SchemaKinds = []string{AppManifestSchema, DeclarativeAgentSchema, APIPluginSchema}

// schemaNames is what each kind is called in a message.
var schemaNames = map[string]string{
	AppManifestSchema:      "app manifest",
	DeclarativeAgentSchema: "declarative agent",
	APIPluginSchema:        "API plugin",
}

//go:embed schemas/*.json
var schemaFiles embed.FS

const (
	schemaFolder = "schemas/"
	schemaIndex  = "index.json"
)

// ShippedSchema is what the index records of one schema: its kind and version, the file it
// is in, where Microsoft publishes it, the day it was read there and its SHA-256.
type ShippedSchema struct {
	Kind    string `json:"kind"`
	Version string `json:"version"`
	File    string `json:"file"`
	URL     string `json:"url"`
	Read    string `json:"read"`
	SHA256  string `json:"sha256"`
}

var shippedSchemas = sync.OnceValue(func() []ShippedSchema {
	var index struct {
		Schemas []ShippedSchema `json:"schemas"`
	}
	if err := json.Unmarshal(schemaFile(schemaIndex), &index); err != nil {
		// The file is built in, and a test reads it: only a broken build gets here.
		panic(schemaIndex + " cannot be read: " + err.Error())
	}
	return index.Schemas
})

func schemaFile(name string) []byte {
	data, err := schemaFiles.ReadFile(schemaFolder + name)
	if err != nil {
		panic(name + " is not built in: " + err.Error())
	}
	return data
}

// ShippedSchemas is what the index records of each of kind's schemas, oldest first.
func ShippedSchemas(kind string) []ShippedSchema {
	found := []ShippedSchema{}
	for _, entry := range shippedSchemas() {
		if entry.Kind == kind {
			found = append(found, entry)
		}
	}
	slices.SortStableFunc(found, func(a, b ShippedSchema) int {
		return slices.Compare(versionOrder(a.Version), versionOrder(b.Version))
	})
	return found
}

// versionOrder is a version's numbers, to order it by: 1.9 comes before 1.10.
func versionOrder(version string) []int {
	numbers := []int{}
	for _, part := range strings.Split(version, ".") {
		number, _ := strconv.Atoi(part)
		numbers = append(numbers, number)
	}
	return numbers
}

// SchemaVersions is the versions of kind shipped, oldest first, as 1.9 (with no v).
func SchemaVersions(kind string) []string {
	versions := []string{}
	for _, entry := range ShippedSchemas(kind) {
		versions = append(versions, entry.Version)
	}
	return versions
}

var readSchemas sync.Map // of "kind version" to *jsonschema.Schema

// Schema is kind's schema at version, read once: an error for one not shipped, which is
// the caller's mistake.
func Schema(kind, version string) (*jsonschema.Schema, error) {
	if !slices.Contains(SchemaVersions(kind), version) {
		return nil, fmt.Errorf("no %s schema %s is shipped", kind, version)
	}
	key := kind + " " + version
	if found, read := readSchemas.Load(key); read {
		return found.(*jsonschema.Schema), nil
	}
	document, err := jsontext.Loads(strings.TrimPrefix(string(schemaFile(kind+"-"+version+".json")), "\ufeff"))
	if err != nil {
		return nil, err
	}
	schema, err := jsonschema.New(document, schemaNames[kind]+" "+version)
	if err != nil {
		return nil, err
	}
	readSchemas.Store(key, schema)
	return schema, nil
}
