package pathlib

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// The Python's answers are POSIX pathlib's (docs/differences.md says what Windows gives).
func TestAPathIsWrittenAsPathlibWritesIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	given, want := []string{}, []string{}
	for path, written := range map[string]string{
		"rules/": "rules", "./rules//a/./b.yaml": "rules/a/b.yaml", "": ".", ".": ".", "/": "/", "//a": "//a", "///a": "/a",
		"a/../b": "a/../b", "/a/": "/a", "..": "..", "./-": "-",
	} {
		given, want = append(given, path), append(want, written)
	}
	if got := Texts(given); !reflect.DeepEqual(got, want) {
		t.Errorf("%q are %q, want %q", given, got, want)
	}
}

func TestANameSplitsAsPathlibSplitsIt(t *testing.T) {
	for path, want := range map[string][3]string{
		"a/b.yaml": {"b.yaml", "b", ".yaml"}, "a/.yaml": {".yaml", ".yaml", ""}, "a/b.": {"b.", "b.", ""},
		"a/b.tar.gz": {"b.tar.gz", "b.tar", ".gz"}, ".": {"", "", ""}, "..": {"..", "..", ""}, "/": {"", "", ""}, "b": {"b", "b", ""},
	} {
		path = filepath.FromSlash(path)
		if got := [3]string{Name(path), Stem(path), Suffix(path)}; got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
}

func TestAPathsParentIsTheFolderItIsIn(t *testing.T) {
	for path, want := range map[string]string{"a/b/c": "a/b", "a": ".", ".": ".", "/": "/", "/a": "/", "/a/b": "/a", "../a": ".."} {
		if got := Parent(filepath.FromSlash(path)); got != filepath.FromSlash(want) {
			t.Errorf("%q is in %q, want %q", path, got, want)
		}
	}
}

func TestANameIsJoinedToItsFolder(t *testing.T) {
	found := Join(".", "a") + " " + Join(filepath.FromSlash("a/"), "b") + " " + Join("a", "b")
	if want := filepath.FromSlash("a a/b a/b"); found != want {
		t.Errorf("joined %q, want %q", found, want)
	}
}

func TestPathsAreSortedStepByStep(t *testing.T) {
	// A folder's own path comes before what is in it, and a-b after a's files.
	paths := []string{filepath.Join("a-b", "c"), filepath.Join("a", "b"), "a"}
	if Sort(paths); !reflect.DeepEqual(paths, []string{"a", filepath.Join("a", "b"), filepath.Join("a-b", "c")}) {
		t.Errorf("sorted %q", paths)
	}
}

func TestEverythingUnderAFolderIsFoundAndALinkedFolderIsNotFollowed(t *testing.T) {
	folder := t.TempDir()
	inside := filepath.Join(folder, "a", "b")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "c.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(folder, "a"), filepath.Join(folder, "again")); err != nil {
		t.Skip("no links here")
	}
	found := Under(folder)
	Sort(found)
	want := []string{filepath.Join(folder, "a"), inside, filepath.Join(inside, "c.txt"), filepath.Join(folder, "again")}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("found %q", found)
	}
	if !IsFolder(want[3]) || IsFile(want[3]) || !IsFile(want[2]) || IsFolder(want[2]) || IsFile(want[2]+"x") || IsFolder(want[2]+"x") {
		t.Error("what is a file and what a folder")
	}
}
