package policy

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
)

// Policies and their tests on disk: which files they are, which folders hold them, and which
// tests belong to which policies.
//
// tfpolicy reads one folder at a time, never looks below it, and says nothing about a folder
// with no policies or a file whose name is nearly right. So all of that is worked out here.

const (
	// Policies is the folder of the policies when none is named.
	Policies = "policies"
	// PolicyEnding and TestEnding are what the names of their files end in.
	PolicyEnding = ".policy.hcl"
	TestEnding   = ".policytest.hcl"
	// testsFolder is the folder of the tests, beside that of the policies.
	testsFolder = "tests"
)

var (
	hclEndings = []string{PolicyEnding, TestEnding}
	// jsonEndings are those of files tfpolicy reads too. Nothing here does, beyond copying
	// them with the rest.
	jsonEndings = []string{".policy.json", ".policytest.json"}
	// policyBlocks are the types of block that are policies.
	policyBlocks = []string{"resource_policy", "module_policy", "provider_policy"}
)

// near is a name close enough to a policy's or a test's to have been meant as one. Terraform
// has files of its own that may say policy too, such as x.policy.tftest.hcl. An i in any case
// is also the two that Turkish has, one without a dot and one with it on the capital.
var near = regexp.MustCompile(`(?i)\.(tf)?pol[i\x{131}\x{130}]c[\pL\pN_-]*(\.tests?)?\.(hcl|json|tf([^\pL\pN_]|$))`)

// Source is a policy or test file: its Text and what is in it, or, with nothing in it, the
// Err that says why it cannot be read.
type Source struct {
	Path string
	Text string
	Body *Body
	Err  *UnreadableError
}

// IsTest reports whether it is a test file rather than a policy file.
func (s *Source) IsTest() bool { return strings.HasSuffix(s.Path, TestEnding) }

// Policies are the policies in it, in the order of the text.
func (s *Source) Policies() []*Block { return s.Body.Of(policyBlocks...) }

// Folder is a folder that holds policies, which is one run of tfpolicy.
type Folder struct {
	Path string
	// TestsPath is the folder its tests are looked for in.
	TestsPath string
	Policies  []*Source
	Tests     []*Source
	// Files is every file in either folder that tfpolicy may read, JSON included.
	Files []string
}

// Tree is the policies at or below Root, and their tests at or below TestsRoot.
type Tree struct {
	Root      string
	TestsRoot string
	// Files is every file named like either, folder by folder.
	Files []string
	// Sources is what is in those of them whose name has the exact ending.
	Sources []*Source
	// Folders is each folder of policies.
	Folders []Folder
	// Strays is the test files that belong to none of them.
	Strays []*Source
	// Links is the linked folders, which are not followed.
	Links []string
}

// policiesFor is the folder that the targets of the test file at test start from: the same
// place below Root as it has below TestsRoot, or its own folder outside that.
func (t *Tree) policiesFor(test string) string {
	folder := pathlib.Parent(test)
	for _, spell := range []func(string) string{absolute, resolved} { // as it is written, then as it leads
		if below, is := within(spell(t.TestsRoot), spell(folder)); is {
			return inside(t.Root, below)
		}
	}
	return folder
}

// Find is the policies at or below root, and their tests at or below tests: when that is "",
// the folder tests beside root if it holds any, else root itself.
//
// Hidden folders are passed over, and so are linked ones, apart from root and tests
// themselves. An Input error when a folder is not there, a file cannot be opened, or there
// are no policies, as nothing would have been checked.
func Find(root, tests string) (*Tree, error) {
	if err := requireFolder(root, "name the folder the policies are in"); err != nil {
		return nil, err
	}
	tests, err := testsRoot(root, tests)
	if err != nil {
		return nil, err
	}
	here, err := list(root)
	if err != nil {
		return nil, err
	}
	there, err := list(tests)
	if err != nil {
		return nil, err
	}
	finder := &finder{tree: &Tree{Root: root, TestsRoot: tests}, read: map[string]*Source{}}
	if err := finder.folders(here, there); err != nil {
		return nil, err
	}
	if len(finder.tree.Folders) == 0 {
		return nil, errs.Inputf("No policies (files ending %s) in %s or its subfolders", PolicyEnding, root).
			WithHint("name the folder they are in; hidden and linked folders are passed over")
	}
	if err := finder.files(here, there); err != nil {
		return nil, err
	}
	return finder.tree, nil
}

func requireFolder(path, hint string) error {
	if pathlib.IsFolder(path) {
		return nil
	}
	what := "no such folder"
	if _, err := os.Stat(path); err == nil {
		what = "not a folder"
	}
	return errs.Inputf("%s: %s", what, path).WithHint("%s", hint)
}

// testsRoot is the folder named for the tests; when that is "", the folder tests beside root
// if a test is in it or below; else root.
func testsRoot(root, named string) (string, error) {
	if named != "" {
		return named, requireFolder(named, "name the folder the tests are in, laid out as the policies")
	}
	beside := filepath.Clean(pathlib.Join(pathlib.Join(root, ".."), testsFolder))
	if !pathlib.IsFolder(beside) {
		return root, nil
	}
	found, err := list(beside)
	if err != nil {
		return "", err
	}
	for _, folder := range found.folders {
		if len(ending(folder.files, TestEnding)) > 0 {
			return beside, nil
		}
	}
	return root, nil
}

// finder puts a tree together from what is at or below its root (here) and the root of its
// tests (there). One of the two may be the other, or inside it.
type finder struct {
	tree *Tree
	read map[string]*Source
}

// folders adds each folder of policies, with its tests.
func (f *finder) folders(here, there listing) error {
	for _, held := range here.folders {
		if len(ending(held.files, PolicyEnding)) == 0 {
			continue
		}
		below, _ := within(f.tree.Root, held.path)
		tests := there.folder(inside(f.tree.TestsRoot, below))
		folder := Folder{Path: held.path, TestsPath: tests.path}
		var err error
		if folder.Policies, err = f.load(ending(held.files, PolicyEnding)); err != nil {
			return err
		}
		if folder.Tests, err = f.load(ending(tests.files, TestEnding)); err != nil {
			return err
		}
		for _, file := range ending(slices.Concat(held.files, tests.files), slices.Concat(hclEndings, jsonEndings)...) {
			if !slices.Contains(folder.Files, file) {
				folder.Files = append(folder.Files, file)
			}
		}
		f.tree.Folders = append(f.tree.Folders, folder)
	}
	return nil
}

// files adds the files and the links, each once, and the tests that belong to no folder.
func (f *finder) files(here, there listing) error {
	lookedAt := map[string]bool{}
	for _, folder := range here.folders {
		lookedAt[resolved(folder.path)] = true
		f.tree.Files = append(f.tree.Files, folder.files...)
	}
	for _, folder := range there.folders {
		if !lookedAt[resolved(folder.path)] {
			f.tree.Files = append(f.tree.Files, folder.files...)
		}
	}
	f.tree.Links = here.links
	for _, link := range there.links {
		if !lookedAt[resolved(pathlib.Parent(link))] {
			f.tree.Links = append(f.tree.Links, link)
		}
	}
	var err error
	if f.tree.Sources, err = f.load(ending(f.tree.Files, hclEndings...)); err != nil {
		return err
	}
	used := map[string]bool{}
	for _, folder := range f.tree.Folders {
		if len(folder.Tests) > 0 {
			used[resolved(folder.TestsPath)] = true
		}
	}
	for _, source := range f.tree.Sources {
		if source.IsTest() && !used[resolved(pathlib.Parent(source.Path))] {
			f.tree.Strays = append(f.tree.Strays, source)
		}
	}
	return nil
}

// load is what is in the files at paths, each read once.
func (f *finder) load(paths []string) ([]*Source, error) {
	var found []*Source
	for _, path := range paths {
		if f.read[path] == nil {
			source, err := load(path)
			if err != nil {
				return nil, err
			}
			f.read[path] = source
		}
		found = append(found, f.read[path])
	}
	return found, nil
}

func load(path string) (*Source, error) {
	file, err := textfiles.Read(path)
	var notText *textfiles.NotTextError
	if errors.As(err, &notText) {
		return &Source{Path: path, Body: &Body{}, Err: &UnreadableError{Line: notText.Line, Reason: "this is not UTF-8 text"}}, nil
	}
	if err != nil {
		return nil, err
	}
	source := &Source{Path: path, Text: file.Text}
	if source.Body, err = Read(file.Text); errors.As(err, &source.Err) {
		source.Body = &Body{}
	}
	return source, nil
}

// ending is those of files whose name has one of endings.
func ending(files []string, endings ...string) []string {
	var found []string
	for _, file := range files {
		if slices.ContainsFunc(endings, func(end string) bool { return strings.HasSuffix(file, end) }) {
			found = append(found, file)
		}
	}
	return found
}

// folderFiles is a folder, and the files in it named like a policy or a test.
type folderFiles struct {
	path  string
	files []string
}

// listing is every folder at or below one, that one first, and the linked folders below it.
// Hidden folders, such as .terraform and .git, are in neither.
type listing struct {
	folders []folderFiles
	links   []string
}

// folder is the one at path, with no files when there is none.
func (l *listing) folder(path string) folderFiles {
	for _, folder := range l.folders {
		if folder.path == path {
			return folder
		}
	}
	return folderFiles{path: path}
}

// list lists root. A folder that cannot be listed is an error.
func list(root string) (listing, error) {
	found := listing{}
	err := found.add(root)
	return found, err
}

func (l *listing) add(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return errs.Inputf("cannot read %s: %s", path, textfiles.Reason(err))
	}
	held := folderFiles{path: path}
	var below []string
	for _, entry := range entries {
		inIt, hidden := pathlib.Join(path, entry.Name()), strings.HasPrefix(entry.Name(), ".")
		isLink := !entry.IsDir() && !entry.Type().IsRegular() && pathlib.IsFolder(inIt) // or a junction, on Windows
		switch {
		case hidden && (entry.IsDir() || isLink):
		case entry.IsDir():
			below = append(below, inIt)
		case isLink:
			l.links = append(l.links, inIt)
		case near.MatchString(entry.Name()):
			held.files = append(held.files, inIt)
		}
	}
	l.folders = append(l.folders, held)
	for _, folder := range below {
		if err := l.add(folder); err != nil {
			return err
		}
	}
	return nil
}

// within is where folder is below top, . for top itself, and whether it is there at all.
func within(top, folder string) (string, bool) {
	below, err := filepath.Rel(top, folder)
	outside := err != nil || below == ".." || strings.HasPrefix(below, ".."+string(filepath.Separator))
	return below, !outside
}

// inside is the path that below, as within gives it, leads to from folder.
func inside(folder, below string) string {
	if below == "." {
		return folder
	}
	return pathlib.Join(folder, below)
}

// absolute is a path from the root of the file system, as it is written.
func absolute(path string) string {
	if full, err := filepath.Abs(path); err == nil {
		return full
	}
	return path
}

// resolved is where a path leads: one spelling, to tell whether two are the same folder.
func resolved(path string) string {
	full := path
	if here, err := os.Getwd(); err == nil && !filepath.IsAbs(path) {
		full = pathlib.Join(here, path)
	}
	if leads, err := filepath.EvalSymlinks(full); err == nil {
		return leads
	}
	return absolute(path)
}
