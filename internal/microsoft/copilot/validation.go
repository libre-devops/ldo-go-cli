package copilot

// Checking Microsoft 365 Copilot and Security Copilot agents offline. Nothing is sent
// anywhere.

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

const (
	agentManifest = "AgentManifest.yaml"
	storeSchema   = "1.0.0"

	packageRule      = "package-layout"
	storePackageRule = "store-package"
)

// storeTypes is what a Security Store package's PackageManifest.yaml may list
// (learn.microsoft.com/en-us/azure/sentinel/isv/publish-agent-to-security-store).
var storeTypes = []string{"CopilotAgent", "SentinelLake", "AzureArmDeployment"}

// Validate is everything found in the agents paths name: folders, zips and files, each
// checked as what it turns out to be: an app package against Microsoft's schemas and rules,
// with the skills it carries; a Security Copilot manifest; a Security Store package's layout
// and the manifest in it; a skill on its own. store adds the store rules. The error is an
// Input error for a path that is not there or cannot be read, or a folder that holds
// nothing this checks.
func Validate(paths []string, store bool) ([]Finding, error) {
	targets := []target{}
	for _, path := range paths {
		found, err := find(path)
		if err != nil {
			return nil, err
		}
		targets = append(targets, found...)
	}
	noted := &report{findings: []Finding{}}
	for _, found := range targets {
		checkTarget(found, noted, store)
	}
	return noted.findings, nil
}

// checkTarget checks one thing found, as its kind says.
func checkTarget(found target, noted *report, store bool) {
	switch found.kind {
	case appPackage:
		checkPackage(found.bundle, noted, store)
	case skillPackage:
		checkUpload(found.bundle, noted)
	case securityCopilotManifest:
		checkSecurityCopilot(found.bundle, found.member, noted, store)
	case storePackage:
		checkStorePackage(found.bundle, noted, store)
	case appManifestFile:
		checkAlone(found, AppManifestSchema, "manifestVersion", noted)
	case declarativeAgentFile:
		checkAlone(found, DeclarativeAgentSchema, "version", noted)
	case apiPluginFile:
		checkAlone(found, APIPluginSchema, "schema_version", noted)
	default:
		checkUnknown(found, noted)
	}
}

// checkUnknown says why something given is none of the things checked.
func checkUnknown(found target, noted *report) {
	from, name := found.bundle, found.bundle.shown
	if from.zipped && inFolder(from) {
		noted.file(name).fail(nil, packageRule, "its files are in a folder: zip what the folder holds")
		return
	}
	if found.member != "" {
		name = from.name(found.member)
	}
	file := noted.file(name)
	if slices.ContainsFunc(dataSuffixes, func(suffix string) bool { return strings.HasSuffix(found.member, suffix) }) {
		if _, isRead := oneDocument(from, found.member, file); !isRead {
			return
		}
	}
	file.fail(nil, "unknown", "is not an app package, a Security Store package, a skill or a Security Copilot manifest")
}

// inFolder reports whether a zip's manifest is one folder down, where it should be at the
// root.
func inFolder(from *bundle) bool {
	return slices.ContainsFunc(from.files, func(file member) bool {
		return depthOf(file.path) == 1 && slices.Contains([]string{appManifest, storeManifest, skillFile}, baseName(file.path))
	})
}

// checkAlone checks an app manifest, a declarative agent or a plugin file on its own
// against its schema, of the version key gives, with no package to look for the files it
// names in.
func checkAlone(found target, kind, key string, noted *report) {
	file := noted.file(found.bundle.name(found.member))
	document, isObject := objectIn(found.bundle, found.member, file)
	if !isObject {
		return
	}
	version := strings.TrimPrefix(written(at(document, key)), "v")
	if slices.Contains(SchemaVersions(kind), version) {
		checkSchema(kind, version, document, file)
	} else {
		file.warn(value.Path{key}, "schema-version", pytext.Repr(version)+" is not a version checked here")
	}
	file.info(nil, "single-file", "checked alone: the package it belongs in was not given")
}

// checkStorePackage checks a Security Store package: PackageManifest.yaml listing what it
// holds, and one folder holding the agent's AgentManifest.yaml, which is checked as a
// manifest.
func checkStorePackage(from *bundle, noted *report, store bool) {
	for _, held := range from.files {
		if hidden(held.path) {
			noted.file(from.name(held.path)).fail(nil, storePackageRule, "a hidden or macOS file has no place in the package")
		}
	}
	file := noted.file(from.name(storeManifest))
	if document, isRead := oneDocument(from, storeManifest, file); isRead {
		if listing, isObject := document.(value.Object); isObject {
			checkStoreManifest(listing, file)
		} else {
			file.fail(nil, storePackageRule, "PackageManifest.yaml is a map")
		}
	}
	agents := []string{}
	for _, held := range from.files {
		if baseName(held.path) == agentManifest {
			agents = append(agents, held.path)
		}
	}
	sort.Strings(agents)
	if len(agents) != 1 {
		noted.file(from.shown).fail(nil, storePackageRule, "holds "+strconv.Itoa(len(agents))+" "+agentManifest+" files, and needs one")
	}
	for _, path := range agents {
		if manifest := checkSecurityCopilot(from, path, noted, store); manifest != nil {
			checkLocalSpecs(from, path, manifest)
		}
	}
}

// checkLocalSpecs checks that a store package carries each API skill group's OpenAPI
// description as a file next to the agent's manifest (openapispec_1.yaml), named by
// OpenApiSpecUrl.
func checkLocalSpecs(from *bundle, path string, manifest *securityManifest) {
	for number, group := range objectsAt(manifest.document, "SkillGroups") {
		settings := objectAt(group, "Settings")
		for _, key := range []string{"OpenApiSpecUrl", "OpenApiSpecURL"} {
			spec, isText := textAt(settings, key)
			if !isText {
				continue
			}
			where := value.Path{"SkillGroups", number, "Settings", key}
			if strings.Contains(spec, "://") {
				manifest.file.warn(where, storePackageRule, "a store package carries the OpenAPI description as a local file, "+
					"such as openapispec_1.yaml beside the manifest")
			} else if found, inside := resolvePath(path, spec); !inside || !from.has(found) {
				manifest.file.fail(where, storePackageRule, spec+" is not in the package")
			}
		}
	}
}

func checkStoreManifest(listing value.Object, file fileReport) {
	entries := listAt(listing, "manifest")
	if len(entries) == 0 {
		file.fail(value.Path{"manifest"}, storePackageRule, "needs a manifest list of what it holds")
	}
	for number, held := range entries {
		where := value.Path{"manifest", number}
		entry, isObject := held.(value.Object)
		if !isObject {
			file.fail(where, storePackageRule, "an entry is a map with id, description, type")
			continue
		}
		for _, key := range []string{"id", "description", "type"} {
			if empty(at(entry, key)) {
				file.fail(where.With(key), storePackageRule, "an entry needs "+key)
			}
		}
		if kind := at(entry, "type"); !empty(kind) && !oneOf(kind, storeTypes) {
			file.fail(where.With("type"), storePackageRule, "is not one of "+strings.Join(storeTypes, ", "))
		}
	}
	if at(objectAt(listing, "schema"), "version") != any(storeSchema) {
		file.fail(value.Path{"schema", "version"}, storePackageRule, "is "+storeSchema)
	}
}
