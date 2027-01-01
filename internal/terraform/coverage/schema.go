// Package coverage is whether a module exposes all its providers offer: every resource in
// the module's own .tf files held against the provider schema, for the arguments and nested
// blocks it never sets, the deprecated ones it still sets, those the provider does not have,
// and a timeouts block it could have and has not. The gaps left on purpose are listed, each
// with its reason, in the module's .schema-coverage.yaml, and an entry that is no gap any
// more is found too. The files are only read. terraform is not part of this package: it is
// found on PATH, and only asked for the schema of a folder that is initialised already. It
// depends only on core and the terraform layer.
package coverage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
)

// The provider schema a module is held against: the resource types of every provider it
// uses, as terraform providers schema -json writes them. Read from a file, or from terraform
// itself, run in a folder that is initialised already: nothing here runs terraform init.

const (
	// builtIn is Terraform's own provider, whose one resource (terraform_data) manages
	// nothing in a cloud.
	builtIn = "terraform.io/builtin/terraform"
	// LockFile is where terraform init writes the version of each provider it chose.
	LockFile   = ".terraform.lock.hcl"
	schemaHint = "write one in the module's folder: terraform providers schema -json"
)

// builtInTypes are the resource types of Terraform's own provider.
var builtInTypes = []string{"terraform_data"}

// Resource is one resource type: the Provider it comes from, by its address, and its Block,
// the arguments and nested blocks the provider has for it.
type Resource struct {
	Provider string
	Block    fields.Object
}

// Schema is the resource types of every provider in a schema, by name, and each provider's
// version, by its address: "" when nothing says which, and a schema never does itself.
type Schema struct {
	Resources map[string]Resource
	Versions  map[string]string
}

// ReadSchema is the schema in text, which is what terraform providers schema -json wrote,
// with the versions of its providers when they are known. Terraform's own provider is left
// out. An Input error when the text is not a provider schema.
func ReadSchema(text string, versions map[string]string) (*Schema, error) {
	var decoded any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		return nil, errs.Inputf("the provider schema is not JSON").WithHint("%s", schemaHint)
	}
	data, isObject := decoded.(map[string]any)
	_, hasFormat := data["format_version"]
	_, hasProviders := data["provider_schemas"]
	if !isObject || (!hasFormat && !hasProviders) {
		return nil, errs.Inputf("the JSON is not a provider schema").WithHint("%s", schemaHint)
	}
	schema := &Schema{Resources: map[string]Resource{}, Versions: map[string]string{}}
	providers := fields.Map(data["provider_schemas"])
	for _, address := range sortedKeys(providers) {
		if strings.HasSuffix(address, builtIn) {
			continue
		}
		schema.Versions[address] = versions[address]
		types := fields.Map(fields.Map(providers[address])["resource_schemas"])
		for name, resource := range types {
			schema.Resources[name] = Resource{Provider: address, Block: fields.Map(fields.Map(resource)["block"])}
		}
	}
	return schema, nil
}

// LoadSchema is the schema in the file at path. An Input error when it cannot be read, or is
// not a provider schema. A file does not say which versions it was written from.
func LoadSchema(path string) (*Schema, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return nil, errs.Inputf("%s", err.Error()).WithHint("%s", schemaHint)
	}
	schema, err := ReadSchema(file.Text, nil)
	if err != nil {
		return nil, errs.Inputf("%s: %s", path, err.Error()).WithHint("%s", errs.HintOf(err))
	}
	return schema, nil
}

// DumpSchema is the schema of the providers folder is initialised with, from tool
// (terraform, or tofu) run there, with the versions its lock file names. A Command error
// saying to initialise the folder when the tool cannot give one: it is never initialised
// from here.
func DumpSchema(ctx context.Context, tool *process.Command, folder string) (*Schema, error) {
	outcome, err := tool.Attempt(ctx, "-chdir="+folder, "providers", "schema", "-json")
	if err != nil {
		return nil, err
	}
	if outcome.Code != 0 {
		return nil, errs.Commandf("%s has no provider schema for %s: %s", tool.Name, folder, said(outcome)).
			WithHint("initialise it first (%s init -backend=false), or give the schema as a file", tool.Name)
	}
	schema, err := ReadSchema(outcome.Out, LockedVersions(folder))
	if err != nil {
		return nil, errs.Commandf("%s gave no provider schema for %s: %s", tool.Name, folder, err.Error())
	}
	return schema, nil
}

// said is the error a tool gave, without the box it draws around it: its exit code when it
// named none.
func said(outcome process.Outcome) string {
	for _, line := range strings.Split(outcome.Err, "\n") {
		if _, after, found := strings.Cut(line, "Error: "); found && strings.TrimSpace(after) != "" {
			return strings.TrimSpace(after)
		}
	}
	return "it ended with exit code " + strconv.Itoa(outcome.Code)
}

// LockedVersions is the version of each provider in folder's lock file, by the provider's
// address: empty when it has none, or one that cannot be read.
func LockedVersions(folder string) map[string]string {
	versions := map[string]string{}
	data, err := os.ReadFile(filepath.Join(folder, LockFile))
	if err != nil {
		return versions
	}
	text, fault := textfiles.Decode(data)
	if fault != "" {
		return versions
	}
	body, err := terraform.Read(text)
	if err != nil {
		return versions
	}
	for _, block := range body.Of("provider") {
		if version, has := block.Get("version"); has && len(block.Labels) > 0 {
			versions[block.Labels[0]] = strings.Trim(version.Text, `"`)
		}
	}
	return versions
}

// sortedKeys is a map's keys, in order.
func sortedKeys[V any](held map[string]V) []string {
	keys := make([]string, 0, len(held))
	for key := range held {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
