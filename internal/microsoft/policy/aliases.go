package policy

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// Azure Policy aliases: which property of a resource each alias reads, and what each
// resource type supports.
//
// An alias is how a rule names a property: Microsoft.Compute/virtualMachines/sku.name
// reads properties.hardwareProfile.vmSize. The mapping is Resource Manager's, not a rule
// of spelling, so it is never guessed: a Catalogue holds the aliases fetched from the
// providers API (FromProvider), saved to a file (WriteCatalogue) and read back
// (ReadCatalogue), so evaluating needs no network. Each resource type also records whether
// it supports tags and a location, which decides what a rule in Indexed mode evaluates.
//
// The path an alias reads is its defaultPath: the path for the latest API version, which
// Azure uses for compliance scans of existing resources. The file is JSON:
//
//	{"version": 1, "resourceTypes": {"Microsoft.Network/networkSecurityGroups": {
//	    "capabilities": ["SupportsLocation", "SupportsTags"],
//	    "aliases": {"Microsoft.Network/networkSecurityGroups/securityRules[*].access": {
//	        "path": "properties.securityRules[*].properties.access", "modifiable": true}}}}}

// FileVersion is the version of the aliases file this reads and writes.
const FileVersion = 1

var namespacePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(\.[A-Za-z][A-Za-z0-9]*)+$`)

// Alias is one alias: its name as Azure writes it, the path it reads, whether Modify may
// change it, and the resource type it is an alias of.
type Alias struct {
	Name         string
	Path         string
	Modifiable   bool
	ResourceType string
}

// IsArrayMember reports whether the alias selects the members of an array (its path has
// [*]).
func (a Alias) IsArrayMember() bool { return strings.Contains(a.Path, "[*]") }

// ResourceType is a resource type: what it supports, and its aliases, in the order given,
// by name in lower case.
type ResourceType struct {
	Name         string
	Capabilities []string
	aliases      map[string]Alias
	order        []string
}

// NewResourceType is a resource type with these capabilities and aliases.
func NewResourceType(name string, capabilities []string, aliases ...Alias) *ResourceType {
	made := &ResourceType{Name: name, Capabilities: capabilities, aliases: map[string]Alias{}}
	for _, alias := range aliases {
		made.addAlias(alias)
	}
	return made
}

func (r *ResourceType) addAlias(alias Alias) {
	key := strings.ToLower(alias.Name)
	if _, there := r.aliases[key]; !there {
		r.order = append(r.order, key)
	}
	r.aliases[key] = alias
}

// Aliases is the type's aliases, in the order given.
func (r *ResourceType) Aliases() []Alias {
	found := make([]Alias, len(r.order))
	for index, key := range r.order {
		found[index] = r.aliases[key]
	}
	return found
}

func (r *ResourceType) capability(name string) bool {
	for _, item := range r.Capabilities {
		if strings.EqualFold(item, name) {
			return true
		}
	}
	return false
}

// SupportsTags reports whether resources of this type take tags.
func (r *ResourceType) SupportsTags() bool { return r.capability("SupportsTags") }

// SupportsLocation reports whether resources of this type have a location.
func (r *ResourceType) SupportsLocation() bool { return r.capability("SupportsLocation") }

// Indexed reports whether a rule in Indexed mode evaluates this type: it takes tags and a
// location.
func (r *ResourceType) Indexed() bool { return r.SupportsTags() && r.SupportsLocation() }

// Catalogue is resource types and their aliases, looked up in any case. Source is the
// file it was read from, for the hint on an alias it lacks.
type Catalogue struct {
	Source  string
	types   map[string]*ResourceType
	order   []string
	aliases map[string]Alias
}

// NewCatalogue is a catalogue of these types.
func NewCatalogue(source string, types ...*ResourceType) *Catalogue {
	made := &Catalogue{Source: source, types: map[string]*ResourceType{}, aliases: map[string]Alias{}}
	for _, item := range types {
		made.Add(item)
	}
	return made
}

// Add adds a resource type, replacing one of the same name in its place. The aliases of
// the type it replaces are still found, as the Python's are.
func (c *Catalogue) Add(item *ResourceType) {
	key := strings.ToLower(item.Name)
	if _, there := c.types[key]; !there {
		c.order = append(c.order, key)
	}
	c.types[key] = item
	for _, alias := range item.Aliases() {
		c.aliases[strings.ToLower(alias.Name)] = alias
	}
}

// ResourceType is the resource type name, in any case, or nil.
func (c *Catalogue) ResourceType(name string) *ResourceType {
	return c.types[strings.ToLower(name)]
}

// Alias is the alias name, in any case, and whether there is one.
func (c *Catalogue) Alias(name string) (Alias, bool) {
	found, ok := c.aliases[strings.ToLower(name)]
	return found, ok
}

// Types is the catalogue's types, in the order added.
func (c *Catalogue) Types() []*ResourceType {
	found := make([]*ResourceType, len(c.order))
	for index, key := range c.order {
		found[index] = c.types[key]
	}
	return found
}

// Len is how many resource types the catalogue has.
func (c *Catalogue) Len() int { return len(c.order) }

// Merged is this catalogue with other's types added, replacing those of the same name.
func (c *Catalogue) Merged(other *Catalogue) *Catalogue {
	result := NewCatalogue(c.Source, c.Types()...)
	for _, item := range other.Types() {
		result.Add(item)
	}
	return result
}

// JSON is the catalogue as the file holds it, sorted so that a diff shows what changed.
func (c *Catalogue) JSON() object {
	types := c.Types()
	sort.SliceStable(types, func(a, b int) bool { return strings.ToLower(types[a].Name) < strings.ToLower(types[b].Name) })
	written := object{}
	for _, item := range types {
		aliases := item.Aliases()
		sort.SliceStable(aliases, func(a, b int) bool { return strings.ToLower(aliases[a].Name) < strings.ToLower(aliases[b].Name) })
		entries := object{}
		for _, alias := range aliases {
			entry := object{{Key: "path", Value: alias.Path}}
			if alias.Modifiable {
				entry = append(entry, object{{Key: "modifiable", Value: true}}...)
			}
			entries = entries.Set(alias.Name, entry)
		}
		capabilities := append([]string{}, item.Capabilities...)
		sort.Strings(capabilities)
		listed := make([]any, len(capabilities))
		for index, capability := range capabilities {
			listed[index] = capability
		}
		written = written.Set(item.Name, object{{Key: "capabilities", Value: listed}, {Key: "aliases", Value: entries}})
	}
	return object{{Key: "version", Value: whole(FileVersion)}, {Key: "resourceTypes", Value: written}}
}

// namespaceOf is the namespace an alias starts with (Microsoft.Network), and whether the
// name is an alias at all.
func namespaceOf(alias string) (string, bool) {
	namespace, _, slashed := strings.Cut(alias, "/")
	if !slashed || !namespacePattern.MatchString(namespace) {
		return "", false
	}
	return namespace, true
}

// FromProvider is the resource types of one provider, as the providers API returns it with
// $expand=resourceTypes/aliases: all of them, or those wanted names (in any case).
func FromProvider(provider any, wanted []string) []*ResourceType {
	data := asObject(value.Normal(provider))
	namespace := textOf(data, "namespace")
	chosen := map[string]bool{}
	for _, name := range wanted {
		chosen[strings.ToLower(name)] = true
	}
	found := []*ResourceType{}
	for _, entry := range listOf(get(data, "resourceTypes")) {
		name := namespace + "/" + textOf(asObject(entry), "resourceType")
		if len(chosen) > 0 && !chosen[strings.ToLower(name)] {
			continue
		}
		found = append(found, providerType(name, asObject(entry)))
	}
	return found
}

func providerType(name string, entry object) *ResourceType {
	capabilities := []string{}
	for _, part := range strings.Split(textOf(entry, "capabilities"), ",") {
		if trimmed := util.PythonStrip(part); trimmed != "" {
			capabilities = append(capabilities, trimmed)
		}
	}
	made := NewResourceType(name, capabilities)
	for _, raw := range listOf(get(entry, "aliases")) {
		alias := asObject(raw)
		aliasName := textOf(alias, "name")
		path := textOf(alias, "defaultPath")
		if path == "" {
			path = latestPath(alias)
		}
		if aliasName == "" || path == "" {
			continue
		}
		attributes := textOf(asObject(get(alias, "defaultMetadata")), "attributes")
		modifiable := strings.Contains(strings.ToLower(attributes), "modifiable")
		made.addAlias(Alias{Name: aliasName, Path: path, Modifiable: modifiable, ResourceType: name})
	}
	return made
}

// latestPath is the path of an alias's newest API version, for one without a defaultPath.
func latestPath(alias object) string {
	newest, newestVersion := object(nil), ""
	for index, raw := range listOf(get(alias, "paths")) {
		entry := asObject(raw)
		version := ""
		for _, item := range listOf(get(entry, "apiVersions")) {
			if text, ok := item.(string); ok && text > version {
				version = text
			}
		}
		if index == 0 || version > newestVersion {
			newest, newestVersion = entry, version
		}
	}
	return textOf(newest, "path")
}

// ReadCatalogue is the catalogue in the file path, as WriteCatalogue saved it, or an
// Input error for a file that is not one.
func ReadCatalogue(path string) (*Catalogue, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return nil, err
	}
	data, err := jsontext.Loads(file.Text)
	if err != nil {
		return nil, errs.Inputf("%s is not JSON: %v", path, err)
	}
	return CatalogueFromJSON(data, path)
}

// CatalogueFromJSON is the catalogue data holds, as Catalogue.JSON gives it, or an Input
// error for anything else. source is the file it came from, or empty.
func CatalogueFromJSON(data any, source string) (*Catalogue, error) {
	shown := source
	if shown == "" {
		shown = "the aliases"
	}
	document, isObject := value.Normal(data).(object)
	written, hasTypes := get(document, "resourceTypes").(object)
	if !isObject || !hasTypes {
		target := source
		if target == "" {
			target = "aliases.json"
		}
		return nil, errs.Inputf("%s is not a file of aliases", shown).
			WithHint("write one with %s", brand.Suggest("azure policy aliases TYPE --save "+target))
	}
	if version := get(document, "version"); !equal(version, whole(FileVersion)) {
		return nil, errs.Inputf("%s is version %s of the aliases file, not %d", shown, pyStr(version), FileVersion)
	}
	types := make([]*ResourceType, 0, len(written))
	for _, pair := range written {
		types = append(types, fileType(pair.Key, asObject(pair.Value)))
	}
	return NewCatalogue(source, types...), nil
}

func fileType(name string, entry object) *ResourceType {
	capabilities := []string{}
	for _, item := range listOf(get(entry, "capabilities")) {
		capabilities = append(capabilities, pyStr(item))
	}
	made := NewResourceType(name, capabilities)
	for _, pair := range asObject(get(entry, "aliases")) {
		alias := asObject(pair.Value)
		modifiable, _ := get(alias, "modifiable").(bool)
		made.addAlias(Alias{Name: pair.Key, Path: textOf(alias, "path"), Modifiable: modifiable, ResourceType: name})
	}
	return made
}

// WriteCatalogue saves catalogue to path, as JSON a diff reads well, making its folder
// when it is missing.
func WriteCatalogue(path string, catalogue *Catalogue) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return errs.Inputf("cannot make the folder for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(jsontext.Dumps(catalogue.JSON(), 2)+"\n"), 0o644); err != nil {
		return errs.Inputf("cannot write %s: %v", path, err)
	}
	return nil
}

// MissingHint is what to run to fetch the aliases of the type or alias name into source.
func MissingHint(name, source string) string {
	namespace, ok := namespaceOf(name)
	if !ok {
		namespace = name
	}
	target := " --save aliases.json"
	if source != "" {
		target = " --save " + source
	}
	return "fetch them with " + brand.Suggest("azure policy aliases "+namespace+target)
}

// Reading documents -----------------------------------------------------------------------

// get is found[key], with key exactly as written, or nil.
func get(found any, key string) any {
	mapping, ok := found.(object)
	if !ok {
		return nil
	}
	held, _ := mapping.Get(key)
	return held
}

// asObject is found when it is an object, else an empty one.
func asObject(found any) object {
	mapping, _ := found.(object)
	return mapping
}

// listOf is found when it is a list, else an empty one.
func listOf(found any) []any {
	items, _ := found.([]any)
	return items
}

// textOf is data[key] as text: empty when it is missing or null, else str() of it.
func textOf(data object, key string) string {
	held, _ := data.Get(key)
	if held == nil {
		return ""
	}
	return pyStr(held)
}
