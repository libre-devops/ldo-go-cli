package copilot

// What a check is given, read: folders, zips and files, each found to be one of the things
// it checks.
//
//   - A Microsoft 365 app package: a folder or a zip with manifest.json at its root.
//   - A Security Store package: a zip (or a folder) with PackageManifest.yaml at its root.
//   - An agent skill: a folder or a zip with SKILL.md at its root (Agent Builder's upload).
//   - A Security Copilot manifest: a YAML or JSON file with a Descriptor.
//   - An app manifest, a declarative agent or an API plugin file, on its own.
//
// A folder that is none of these is searched (not into hidden folders) for any of them, so
// a folder of rendered agents is checked whole. A package's files are read into a bundle,
// by their paths inside it, so a folder and a zip are checked alike.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

// kind is what a thing given to check turns out to be.
type kind int

const (
	unknown kind = iota
	appPackage
	storePackage
	skillPackage
	securityCopilotManifest
	appManifestFile
	declarativeAgentFile
	apiPluginFile
)

const (
	appManifest   = "manifest.json"
	storeManifest = "PackageManifest.yaml"
	skillFile     = "SKILL.md"

	byteOrderMark = "\ufeff"
)

// The limits here, as variables for a test to lower.
var (
	// maxFile is the biggest file read from a folder or a zip: past this, a package is too
	// big for any route.
	maxFile int64 = 64 << 20
	// maxSearch is how deep a folder that is not a package is searched for packages.
	maxSearch = 6
)

// dataSuffixes are the files read to see what they are.
var dataSuffixes = []string{".json", ".yaml", ".yml"}

// markers is the file at a package's root that says which package it is.
var markers = []struct {
	file string
	kind kind
}{{appManifest, appPackage}, {storeManifest, storePackage}, {skillFile, skillPackage}}

// member is one file of a package: its path inside it, with forward slashes, and its data.
type member struct {
	path string
	data []byte
}

// skipped is a file of a package too big to read, and its size.
type skipped struct {
	path string
	size int64
}

// bundle is the files of a package, and how a finding names it: shown is the folder or the
// zip, and a file in a zip is archive.zip!member. size is a zip's own size.
type bundle struct {
	shown   string
	files   []member
	at      map[string]int
	zipped  bool
	size    int64
	skipped []skipped
}

func newBundle(shown string) *bundle { return &bundle{shown: shown, at: map[string]int{}} }

// add keeps a file's data: a zip may name a file twice, and the last is the one kept.
func (b *bundle) add(path string, data []byte) {
	if index, known := b.at[path]; known {
		b.files[index].data = data
		return
	}
	b.at[path] = len(b.files)
	b.files = append(b.files, member{path, data})
}

// name is how a finding names the file path of this package.
func (b *bundle) name(path string) string {
	switch {
	case b.zipped:
		return b.shown + "!" + path
	case path == "":
		return b.shown
	}
	return pathlib.Join(b.shown, filepath.FromSlash(path))
}

func (b *bundle) has(path string) bool {
	_, known := b.at[path]
	return known
}

// tooBig reports whether the package has a file path that was too big to read.
func (b *bundle) tooBig(path string) bool {
	return !b.has(path) && slices.ContainsFunc(b.skipped, func(big skipped) bool { return big.path == path })
}

// data is the file path's bytes, and nothing when the package has no such file.
func (b *bundle) data(path string) []byte {
	if index, known := b.at[path]; known {
		return b.files[index].data
	}
	return nil
}

// text is the file path as text: an Input error when it is too big to read, or not UTF-8.
func (b *bundle) text(path string) (string, error) {
	if b.tooBig(path) {
		return "", errs.Inputf("%s is too big to check", b.name(path))
	}
	text, isText := textOf(b.data(path))
	if !isText {
		return "", errs.Inputf("%s is not UTF-8 text", b.name(path))
	}
	return text, nil
}

// textOf is data as UTF-8 text, a byte order mark at its front passed over, and whether it
// is any.
func textOf(data []byte) (string, bool) {
	return strings.TrimPrefix(string(data), byteOrderMark), utf8.Valid(data)
}

// under is the files under folder (a path inside the package), by their paths there.
func (b *bundle) under(folder string) []member {
	prefix := ""
	if strings.Trim(folder, "/") != "" {
		prefix = strings.TrimRight(folder, "/") + "/"
	}
	found := []member{}
	for _, file := range b.files {
		if inside, isUnder := strings.CutPrefix(file.path, prefix); isUnder {
			found = append(found, member{inside, file.data})
		}
	}
	return found
}

// target is one thing found to check: its kind, the package it is (or is in), and for a
// single file, which member of the bundle it is.
type target struct {
	kind   kind
	bundle *bundle
	member string
}

// find is what path holds to check: an Input error when it is not there or cannot be read,
// and when a folder holds nothing this checks.
func find(path string) ([]target, error) {
	path = pathlib.Text(path)
	info, err := os.Stat(path)
	if err != nil {
		return nil, errs.Inputf("%s does not exist", path).WithHint("name agent folders, zips or files")
	}
	if !info.IsDir() {
		found, err := fileTarget(path)
		if err != nil {
			return nil, err
		}
		return []target{found}, nil
	}
	found, err := search(path, 0)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errs.Inputf("%s holds nothing this checks", path).
			WithHint("name a folder or zip with manifest.json, PackageManifest.yaml or SKILL.md at its root, " +
				"or a Security Copilot manifest")
	}
	return found, nil
}

// search is the package a folder is, or else what it holds, down to maxSearch folders.
func search(folder string, depth int) ([]target, error) {
	marked, isMarked, err := markedFolder(folder)
	switch {
	case err != nil:
		return nil, err
	case isMarked:
		return []target{marked}, nil
	case depth >= maxSearch:
		return nil, nil
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, unreadable(folder, err)
	}
	children := []string{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") {
			children = append(children, pathlib.Join(folder, entry.Name()))
		}
	}
	pathlib.Sort(children)
	found := []target{}
	for _, child := range children {
		inside, err := childTargets(child, depth)
		if err != nil {
			return nil, err
		}
		found = append(found, inside...)
	}
	return found, nil
}

// childTargets is what a file or folder in a searched folder holds to check.
func childTargets(child string, depth int) ([]target, error) {
	var found target
	var err error
	switch suffix := pathlib.Suffix(child); {
	case pathlib.IsFolder(child):
		return search(child, depth+1)
	case suffix == ".zip":
		found, err = readZip(child)
	case slices.Contains(dataSuffixes, suffix) && dataKind(child) == securityCopilotManifest:
		found, err = single(child, securityCopilotManifest)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []target{found}, nil
}

// markedFolder is the package a folder is, by the file at its root that says which, and
// whether it is one.
func markedFolder(folder string) (target, bool, error) {
	for _, marker := range markers {
		if pathlib.IsFile(pathlib.Join(folder, marker.file)) {
			found, err := readFolder(folder)
			return target{kind: marker.kind, bundle: found}, err == nil, err
		}
	}
	return target{}, false, nil
}

// fileTarget is a file given on its own: a zip, the package whose marker it is, or a JSON or
// YAML file by its keys.
func fileTarget(path string) (target, error) {
	if pathlib.Suffix(path) == ".zip" {
		return readZip(path)
	}
	for _, marker := range markers {
		if pathlib.Name(path) != marker.file {
			continue
		}
		if marked, isMarked, err := markedFolder(pathlib.Parent(path)); err != nil || isMarked {
			return marked, err
		}
	}
	found := unknown
	if slices.Contains(dataSuffixes, pathlib.Suffix(path)) {
		found = dataKind(path)
	}
	return single(path, found)
}

func single(path string, found kind) (target, error) {
	data, err := readFile(path)
	if err != nil {
		return target{}, err
	}
	alone := newBundle(pathlib.Parent(path))
	alone.add(pathlib.Name(path), data)
	return target{found, alone, pathlib.Name(path)}, nil
}

// dataKind is what a JSON or YAML file is, by its keys: unknown when it cannot be read.
func dataKind(path string) kind {
	data, err := readFile(path)
	if err != nil {
		return unknown
	}
	text, isText := textOf(data)
	if !isText {
		return unknown
	}
	document, err := load(pathlib.Name(path), text)
	if err != nil {
		return unknown
	}
	return kindOf(document)
}

// kindOf is what a document is, by its keys.
func kindOf(document any) kind {
	object := objectOf(document)
	version, _ := textAt(object, "version")
	switch {
	case object.Has("Descriptor"):
		return securityCopilotManifest
	case object.Has("manifestVersion"):
		return appManifestFile
	case object.Has("schema_version") && object.Has("namespace"):
		return apiPluginFile
	case strings.HasPrefix(version, "v1.") && object.Has("name"):
		return declarativeAgentFile
	}
	return unknown
}

// load is a JSON or YAML file's one document, by its name's suffix: an Input error saying
// what is wrong when it cannot be read.
func load(name, text string) (any, error) {
	if strings.HasSuffix(name, ".json") {
		document, err := jsontext.Loads(text)
		if jsontext.TooDeep(err) {
			return nil, errs.Inputf("it is not JSON this reads: it is nested too deep")
		}
		if err != nil {
			return nil, errs.Inputf("it is not JSON: %s", err)
		}
		return document, nil
	}
	parsed, err := yamlreader.Parse(text)
	if err != nil {
		return nil, err
	}
	if len(parsed.Documents) != 1 {
		return nil, errs.Inputf("it does not hold one YAML document")
	}
	return parsed.Documents[0], nil
}

// readFolder is every file under folder, hidden ones too (a package should have none).
func readFolder(folder string) (*bundle, error) {
	found := newBundle(folder)
	paths := pathlib.Under(folder)
	pathlib.Sort(paths)
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		inside, err := filepath.Rel(folder, path)
		if err != nil {
			return nil, unreadable(path, err)
		}
		inside = filepath.ToSlash(inside)
		if info.Size() > maxFile {
			found.skipped = append(found.skipped, skipped{inside, info.Size()})
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, unreadable(path, err)
		}
		found.add(inside, data)
	}
	return found, nil
}

func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, unreadable(path, err)
	}
	if info.Size() > maxFile {
		return nil, errs.Inputf("%s is too big to check", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, unreadable(path, err)
	}
	return data, nil
}

func unreadable(path string, err error) error {
	return errs.Inputf("cannot read %s: %s", path, textfiles.OSFault(err, path))
}

// depthOf is how many folders deep a file is in its package: 0 at the root.
func depthOf(path string) int {
	deep := -1
	for _, part := range strings.Split(path, "/") {
		if part != "" && part != "." {
			deep++
		}
	}
	if strings.HasPrefix(path, "/") {
		deep++
	}
	return deep
}

// hidden reports whether a file is hidden, or a macOS leftover: a name or folder starting
// with a dot, or __MACOSX.
func hidden(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool {
		return strings.HasPrefix(part, ".") || part == "__MACOSX"
	})
}

// baseName is the last step of a path inside a package.
func baseName(path string) string { return path[strings.LastIndexByte(path, '/')+1:] }

// oneDocument is a file of a package read as one document, or its Fail noted: what is
// wrong with it.
func oneDocument(from *bundle, path string, file fileReport) (any, bool) {
	text, err := from.text(path)
	if err == nil {
		var document any
		if document, err = load(path, text); err == nil {
			return document, true
		}
	}
	file.fail(nil, "parse", err.Error())
	return nil, false
}

// objectIn is the map a file of a package holds, and whether it holds one, or its Fail
// noted.
func objectIn(from *bundle, path string, file fileReport) (value.Object, bool) {
	document, isRead := oneDocument(from, path, file)
	object, isObject := document.(value.Object)
	if isRead && !isObject {
		file.fail(nil, "parse", "it does not hold a JSON object")
	}
	return object, isObject
}
