package copilot

// Microsoft 365 Copilot app packages, checked offline: the app manifest, the declarative
// agent and API plugins it names, and the skills they carry.
//
// Each file is checked against Microsoft's schema of the version it declares, read as draft
// 7. Then the rules the schemas do not hold, from Microsoft's references:
//
//   - the app manifest is 1.19 or later: 1.18 has no published schema, and copilotAgents
//     came in 1.19 (learn.microsoft.com/en-us/microsoft-365/extensibility/schema/);
//   - its version does not start with 0, which the organisation catalog refuses
//     (VersionHasMajorLessThan1), and its developer pages are HTTPS
//     (learn.microsoft.com/en-us/graph/api/teamsapp-publish);
//   - the colour icon is a 192 x 192 PNG and the outline icon a 32 x 32 PNG with
//     transparency;
//   - every file the manifests name is in the package, and nothing else is (a zip's hidden
//     files fail, its other extra files warn);
//   - a declarative agent's skills are folders inside the package, relative, with forward
//     slashes and no .., each a skill, 8 at most and 350 files between them; WebSearch
//     sites have at most two path segments and no query string; embedded files are not
//     usable from a package yet.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// maxPackage is the whole app package, through Agents Toolkit: a variable for a test to
// lower.
var maxPackage int64 = 10 << 20

var (
	appVersion    = regexp.MustCompile(`^(?:0|[1-9]\p{Nd}*)\.(?:0|[1-9]\p{Nd}*)\.(?:0|[1-9]\p{Nd}*)(?:[-+][0-9A-Za-z.+-]+)?$`)
	schemaVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)$`)
	pngStart      = []byte("\x89PNG\r\n\x1a\n")
)

// iconSizes is each icon's width and height.
var iconSizes = []struct {
	key  string
	size int
}{{"color", 192}, {"outline", 32}}

// tiers is what each capability needs of a user (learn.microsoft.com/en-us/plugins/prerequisites):
// nothing, pay-as-you-go or a licence, or a Microsoft 365 Copilot licence. One capability
// that needs a licence shuts unlicensed users out of the agent.
var tiers = map[string]int{
	"WebSearch":             0,
	"CodeInterpreter":       0,
	"GraphicArt":            0,
	"OneDriveAndSharePoint": 1,
	"GraphConnectors":       1,
	"Dataverse":             1,
	"EmbeddedKnowledge":     1,
	"Email":                 2,
	"People":                2,
	"TeamsMessages":         2,
	"Meetings":              2,
}

var tierNames = []string{"none (Copilot Chat without a licence)", "pay-as-you-go or a licence", "licence"}

// appCheck is an app package being checked: its files, where findings go, whether the
// store's rules apply, which files the manifests name, and the agent's names as each file
// gives it.
type appCheck struct {
	bundle     *bundle
	report     *report
	store      bool
	referenced map[string]bool
	names      yamltext.Ordered
}

// checkPackage checks an app package: its manifest and everything that names.
func checkPackage(from *bundle, report *report, store bool) {
	check := &appCheck{bundle: from, report: report, store: store, referenced: map[string]bool{appManifest: true}}
	file := report.file(from.name(appManifest))
	manifest, isObject := objectIn(from, appManifest, file)
	if !isObject {
		return
	}
	checkManifestSchema(manifest, file)
	checkManifest(manifest, file)
	check.icons(manifest, file)
	check.agents(manifest, file)
	check.manifestSkills(manifest, file)
	check.otherFiles(manifest, file)
	check.layout()
	if !store {
		return
	}
	checkManifestText(manifest, file)
	names := check.names
	if short, isText := textAt(objectAt(manifest, "name"), "short"); isText {
		names = append(yamltext.Ordered{{Key: "manifest.json name.short", Value: short}}, names...)
	}
	checkNames(names, file)
}

// checkSchema checks a document against kind's schema at version, noting what it breaks.
func checkSchema(kind, version string, document any, file fileReport) {
	schema, err := Schema(kind, version)
	if err != nil {
		// Every version given here is one shipped, and a test reads them all.
		panic(err)
	}
	for _, problem := range schema.Check(document) {
		level := Warn
		if problem.Severity == "error" {
			level = Fail
		}
		file.note(level, problem.Path, "schema", problem.Message)
	}
}

func checkManifestSchema(manifest value.Object, file fileReport) {
	const rule = "manifest-version"
	where := value.Path{"manifestVersion"}
	version, isText := textAt(manifest, "manifestVersion")
	if !isText {
		file.fail(where, rule, "needs a manifestVersion")
		return
	}
	shipped := SchemaVersions(AppManifestSchema)
	first, last := shipped[0], shipped[len(shipped)-1]
	switch {
	case slices.Contains(shipped, version):
		checkSchema(AppManifestSchema, version, manifest, file)
		if address, isText := textAt(manifest, "$schema"); isText && !strings.Contains(address, "/v"+version+"/") {
			file.warn(value.Path{"$schema"}, rule, "names another version than "+version)
		}
	case beforeCopilot(version):
		level := Warn
		if manifest.Has("copilotAgents") {
			level = Fail
		}
		file.note(level, where, rule, version+" has no published schema, and copilotAgents needs 1.19 or later: use "+last)
	default:
		file.warn(where, rule, fmt.Sprintf("%s is not one of the versions checked here (%s to %s), "+
			"so it is not checked against a schema", version, first, last))
	}
}

// beforeCopilot reports whether an app manifest's version is before 1.19, the first with
// copilotAgents.
func beforeCopilot(version string) bool {
	parts := schemaVersion.FindStringSubmatch(version)
	if parts == nil {
		return false
	}
	major, tooBig := strconv.Atoi(parts[1])
	minor, tooLong := strconv.Atoi(parts[2])
	return tooBig == nil && (major < 1 || major == 1 && tooLong == nil && minor < 19)
}

func checkManifest(manifest value.Object, file fileReport) {
	if version, isText := textAt(manifest, "version"); isText {
		where := value.Path{"version"}
		if !appVersion.MatchString(version) {
			file.fail(where, "app-version", pytext.Repr(version)+" is not a version such as 1.0.0")
		} else if strings.HasPrefix(version, "0") {
			file.fail(where, "app-version", "starts with 0, which the organisation catalog refuses (VersionHasMajorLessThan1)")
		}
	}
	developer := objectAt(manifest, "developer")
	for _, key := range []string{"websiteUrl", "privacyUrl", "termsOfUseUrl"} {
		if address, isText := textAt(developer, key); isText && !strings.HasPrefix(util.ASCIILower(address), "https://") {
			file.fail(value.Path{"developer", key}, "app-https", "is not an HTTPS address")
		}
	}
	description, isObject := at(manifest, "description").(value.Object)
	if isObject && value.Same(at(description, "short"), at(description, "full")) {
		file.warn(value.Path{"description"}, "app-description", "the short and full descriptions differ")
	}
}

func (c *appCheck) icons(manifest value.Object, file fileReport) {
	icons := objectAt(manifest, "icons")
	for _, icon := range iconSizes {
		named, isText := textAt(icons, icon.key)
		if !isText {
			continue
		}
		where := value.Path{"icons", icon.key}
		found, inside := resolvePath(appManifest, named)
		if !inside || !c.bundle.has(found) {
			file.fail(where, "missing-file", named+" is not in the package")
			continue
		}
		c.referenced[found] = true
		checkIcon(c.bundle.data(found), icon.key, icon.size, file)
	}
}

func checkIcon(data []byte, key string, size int, file fileReport) {
	where := value.Path{"icons", key}
	width, height, alpha, isPNG := pngHeader(data)
	if !isPNG {
		file.fail(where, "icon", "is not a PNG")
		return
	}
	if width != uint32(size) || height != uint32(size) {
		file.fail(where, "icon", fmt.Sprintf("is %d x %d; the %s icon is %d x %d", width, height, key, size, size))
	}
	if key == "outline" && !alpha {
		file.warn(where, "icon", "has no transparency: it is white on transparent")
	}
}

// pngHeader is a PNG's width, height and whether it can be transparent (an alpha channel,
// or a tRNS chunk), and whether data is a PNG at all.
func pngHeader(data []byte) (width, height uint32, alpha, isPNG bool) {
	if len(data) < 26 || !bytes.HasPrefix(data, pngStart) || string(data[12:16]) != "IHDR" {
		return 0, 0, false, false
	}
	const grayAlpha, colourAlpha = 4, 6
	head, _, _ := bytes.Cut(data, []byte("IDAT"))
	alpha = data[25] == grayAlpha || data[25] == colourAlpha || bytes.Contains(head, []byte("tRNS"))
	return binary.BigEndian.Uint32(data[16:20]), binary.BigEndian.Uint32(data[20:24]), alpha, true
}

func (c *appCheck) agents(manifest value.Object, file fileReport) {
	for number, entry := range listAt(objectAt(manifest, "copilotAgents"), "declarativeAgents") {
		named, isText := textAt(objectOf(entry), "file")
		if !isText {
			continue
		}
		found, inside := resolvePath(appManifest, named)
		if !inside || !c.bundle.has(found) {
			file.fail(value.Path{"copilotAgents", "declarativeAgents", number, "file"}, "missing-file", named+" is not in the package")
			continue
		}
		c.referenced[found] = true
		c.agent(found)
	}
}

// agent checks the declarative agent path of the package, and what it names.
func (c *appCheck) agent(path string) {
	file := c.report.file(c.bundle.name(path))
	agent, isObject := objectIn(c.bundle, path, file)
	if !isObject {
		return
	}
	checkVersioned(DeclarativeAgentSchema, "version", agent, file)
	c.name(path+" name", agent, "name")
	checkAgent(agent, file)
	checkWebSearch(agent, file)
	checkTier(agent, file)
	c.actions(path, agent, file)
	c.agentSkills(path, agent, file)
	if c.store {
		checkAgentForStore(agent, file)
	}
}

// name keeps the name a file gives the agent, by where it is.
func (c *appCheck) name(where string, document value.Object, key string) {
	if name, isText := textAt(document, key); isText {
		c.names = c.names.Set(where, name)
	}
}

// checkVersioned checks a declarative agent or a plugin against the schema of the version
// its key gives.
func checkVersioned(kind, key string, document value.Object, file fileReport) {
	const rule = "schema-version"
	where := value.Path{key}
	given := at(document, key)
	text, _ := given.(string)
	parts := schemaVersion.FindStringSubmatch(text)
	if parts == nil {
		file.fail(where, rule, pytext.Repr(given)+" is not a version such as v1.9")
		return
	}
	version := parts[1] + "." + parts[2]
	shipped := SchemaVersions(kind)
	if !slices.Contains(shipped, version) {
		file.warn(where, rule, fmt.Sprintf("%s is not one of the %s versions checked here (v%s to v%s), "+
			"so it is not checked against a schema", text, schemaNames[kind], shipped[0], shipped[len(shipped)-1]))
		return
	}
	checkSchema(kind, version, document, file)
}

func checkAgent(agent value.Object, file fileReport) {
	if !filled(at(agent, "instructions")) {
		file.warn(value.Path{"instructions"}, "agent-instructions", "has no instructions: the 1.9 schema lets it go, "+
			"its reference says they are required, and an agent without them has no behaviour of its own")
	}
	if empty(at(agent, "conversation_starters")) {
		file.warn(value.Path{"conversation_starters"}, "agent-starters", "has no conversation starters")
	}
	for number, capability := range objectsAt(agent, "capabilities") {
		if at(capability, "name") == any("EmbeddedKnowledge") {
			file.warn(value.Path{"capabilities", number}, "agent-capability", "EmbeddedKnowledge is not usable from an app package yet: "+
				"Microsoft's reference says embedded files are not enabled")
		}
	}
}

func checkWebSearch(agent value.Object, file fileReport) {
	for number, capability := range objectsAt(agent, "capabilities") {
		if at(capability, "name") != any("WebSearch") {
			continue
		}
		for siteNumber, site := range listAt(capability, "sites") {
			address, isText := textAt(objectOf(site), "url")
			if !isText {
				continue
			}
			where := value.Path{"capabilities", number, "sites", siteNumber, "url"}
			parts := splitAddress(address)
			if parts.malformed {
				file.fail(where, "agent-web-search", "is not an address that can be read")
				continue
			}
			if parts.query != "" {
				file.fail(where, "agent-web-search", "a site has no query string")
			}
			if len(strings.FieldsFunc(parts.path, func(char rune) bool { return char == '/' })) > 2 {
				file.fail(where, "agent-web-search", "a site has at most two path segments")
			}
		}
	}
}

func checkTier(agent value.Object, file fileReport) {
	tier, reason := 0, ""
	for _, capability := range objectsAt(agent, "capabilities") {
		name, _ := textAt(capability, "name")
		if tiers[name] > tier {
			tier, reason = tiers[name], ", because of "+name
		}
	}
	file.info(value.Path{"capabilities"}, "agent-licence", "a user needs: "+tierNames[tier]+reason)
}

func (c *appCheck) actions(path string, agent value.Object, file fileReport) {
	for number, action := range listAt(agent, "actions") {
		named, isText := textAt(objectOf(action), "file")
		if !isText {
			continue
		}
		found, inside := resolvePath(path, named)
		if !inside || !c.bundle.has(found) {
			file.fail(value.Path{"actions", number, "file"}, "missing-file", named+" is not there")
			continue
		}
		c.referenced[found] = true
		c.plugin(found)
	}
}

// plugin checks the API plugin path of the package, and the files it names.
func (c *appCheck) plugin(path string) {
	file := c.report.file(c.bundle.name(path))
	plugin, isObject := objectIn(c.bundle, path, file)
	if !isObject {
		return
	}
	checkVersioned(APIPluginSchema, "schema_version", plugin, file)
	c.name(path+" name_for_human", plugin, "name_for_human")
	for _, named := range pluginFiles(plugin) {
		c.namedFile(path, named.file, named.where, "is not in the package", file)
	}
}

// namedFile notes that the file base names another: a Fail when it is not in the package or
// is an address that cannot be read, and nothing for any other address or a path that
// leaves the package.
func (c *appCheck) namedFile(base, named string, where value.Path, missing string, file fileReport) {
	found, inside := resolvePath(base, named)
	switch {
	case splitAddress(named).malformed:
		file.fail(where, "missing-file", named+" is not an address that can be read")
	case !inside:
	case c.bundle.has(found):
		c.referenced[found] = true
	default:
		file.fail(where, "missing-file", named+" "+missing)
	}
}

// pluginFile is a file a plugin names, and where it does.
type pluginFile struct {
	where value.Path
	file  string
}

// pluginFiles is the files a plugin names: each runtime's OpenAPI description or MCP tool
// list, and each function's card template.
func pluginFiles(plugin value.Object) []pluginFile {
	found := []pluginFile{}
	keep := func(held any, where ...any) {
		if file, isText := held.(string); isText {
			found = append(found, pluginFile{where, file})
		}
	}
	for number, runtime := range listAt(plugin, "runtimes") {
		keep(dig(runtime, "spec", "url"), "runtimes", number, "spec", "url")
		keep(dig(runtime, "spec", "mcp_tool_description", "file"), "runtimes", number, "spec", "mcp_tool_description", "file")
	}
	for number, function := range listAt(plugin, "functions") {
		keep(dig(function, "capabilities", "response_semantics", "static_template", "file"),
			"functions", number, "capabilities", "response_semantics", "static_template", "file")
	}
	return found
}

func (c *appCheck) agentSkills(path string, agent value.Object, file fileReport) {
	files := []int{}
	for number, entry := range listAt(agent, "agent_skills") {
		folder, isText := textAt(objectOf(entry), "folder")
		if !isText {
			continue
		}
		if count, isSkill := c.skillFolder(path, folder, file, value.Path{"agent_skills", number, "folder"}); isSkill {
			files = append(files, count)
		}
	}
	checkAgentTotal(files, file)
}

// skillFolder checks the skill folder that the file base names: how many files it has, and
// whether it is a folder of the package.
func (c *appCheck) skillFolder(base, folder string, file fileReport, where value.Path) (int, bool) {
	if strings.Contains(folder, `\`) || strings.HasPrefix(folder, "/") || slices.Contains(strings.Split(folder, "/"), "..") {
		file.fail(where, "skill-folder", "is relative, with forward slashes and no ..")
		return 0, false
	}
	found, inside := resolvePath(base, folder)
	files := []member{}
	if inside {
		files = c.bundle.under(found)
	}
	if len(files) == 0 {
		file.fail(where, "skill-folder", folder+" is not a folder in the package")
		return 0, false
	}
	for _, held := range files {
		c.referenced[found+"/"+held.path] = true
	}
	return checkSkill(c.bundle, found, c.report, baseName(strings.TrimRight(found, "/"))), true
}

// manifestSkills checks the app manifest's own skills (agentSkills, for Copilot Chat).
func (c *appCheck) manifestSkills(manifest value.Object, file fileReport) {
	for number, entry := range listAt(manifest, "agentSkills") {
		if folder, isText := textAt(objectOf(entry), "folder"); isText {
			c.skillFolder(appManifest, folder, file, value.Path{"agentSkills", number, "folder"})
		}
	}
}

// otherFiles checks the files an app manifest names besides its icons and agents:
// connectors' tool descriptions and localisation files.
func (c *appCheck) otherFiles(manifest value.Object, file fileReport) {
	named := []any{}
	for _, connector := range listAt(manifest, "agentConnectors") {
		named = append(named, dig(connector, "toolSource", "remoteMcpServer", "mcpToolDescription", "file"))
	}
	localisation := objectAt(manifest, "localizationInfo")
	named = append(named, at(localisation, "defaultLanguageFile"))
	for _, language := range listAt(localisation, "additionalLanguages") {
		named = append(named, at(objectOf(language), "file"))
	}
	for _, held := range named {
		if path, isText := held.(string); isText {
			c.namedFile(appManifest, path, nil, "is named and is not in the package", file)
		}
	}
}

// layout checks that a zip holds only what its manifests name, and no hidden files; a
// folder's other files are only said, since a packager may leave them out.
func (c *appCheck) layout() {
	const rule = "package-layout"
	whole := c.report.file(c.bundle.shown)
	concealed, others := c.extra()
	if !c.bundle.zipped {
		if extra := append(concealed, others...); len(extra) > 0 {
			sort.Strings(extra)
			whole.info(nil, rule, "files nothing names, left out of a package: "+listed(extra))
		}
		return
	}
	for _, path := range concealed {
		c.report.file(c.bundle.name(path)).fail(nil, rule, "a hidden file has no place in a package")
	}
	if len(others) > 0 {
		whole.warn(nil, rule, "holds files nothing names: "+listed(others))
	}
	if c.bundle.size > maxPackage {
		whole.warn(nil, "package-size", "is over 10 MB, the most Agents Toolkit packages")
	}
}

// extra is the files nothing names, in order: the hidden ones, and the others.
func (c *appCheck) extra() (concealed, others []string) {
	all := map[string]bool{}
	for _, file := range c.bundle.files {
		all[file.path] = true
	}
	for _, file := range c.bundle.skipped {
		all[file.path] = true
	}
	for path := range all {
		switch {
		case c.referenced[path]:
		case hidden(path):
			concealed = append(concealed, path)
		default:
			others = append(others, path)
		}
	}
	sort.Strings(concealed)
	sort.Strings(others)
	return concealed, others
}

func listed(paths []string) string {
	const most = 5
	if len(paths) <= most {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:most], ", "), len(paths)-most)
}
