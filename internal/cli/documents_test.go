package cli

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The twin of the Python ldo's tests/cli/test_documents.py: what the json and yaml
// commands share. The commands' own tests run it end to end; these are the edges they do
// not reach, and after them what the Python's pathlib and decoder do for it unasked.

func TestAMissingFileIsNamed(t *testing.T) {
	h := newHarness(t, nil)
	path := filepath.Join(t.TempDir(), "gone.yaml")
	if _, err := readSource(h.rt, path, "YAML", ""); !errs.Is(err, errs.Input) || err.Error() != "no such file: "+path {
		t.Errorf("%v", err)
	}
}

func TestAFileThatIsNotUTF8CannotBeRead(t *testing.T) {
	h := newHarness(t, nil)
	path := documentFile(t, t.TempDir(), "latin.yaml", "a: \xff\n")
	if _, err := readSource(h.rt, path, "YAML", ""); !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), "cannot read "+path) {
		t.Errorf("%v", err)
	}
}

func TestFilesUnderAFolderAreInOrderAndAFileIsItself(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"b.yml", "a/c.yaml", "a/d.json", "e.yaml"} {
		documentFile(t, folder, name, "x: 1\n")
	}
	given := filepath.Join(folder, "given.txt")
	found, err := filesUnder([]string{folder, given}, yamlSuffixes)
	want := []string{filepath.Join(folder, "a", "c.yaml"), filepath.Join(folder, "b.yml"), filepath.Join(folder, "e.yaml"), given}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("%v, %v", found, err)
	}
}

func TestALabelIsThePathOrStdin(t *testing.T) {
	if got := sourceLabel("-"); got != "stdin" {
		t.Error(got)
	}
	if got := sourceLabel("a/b.yaml"); got != "a/b.yaml" {
		t.Error(got)
	}
}

func TestAValueIsTextAsItIsAndTheRestJSON(t *testing.T) {
	cases := []struct {
		held any
		want string
	}{
		{"text", "text"},
		{math.Inf(1), ".inf"},
		{math.Inf(-1), "-.inf"},
		{math.NaN(), ".nan"},
		{1.5, "1.5"},
		{nil, "null"},
		{yamltext.Ordered{{Key: "a", Value: []any{1, "é"}}}, `{"a": [1, "é"]}`},
	}
	for _, c := range cases {
		if got := valueText(c.held, false); got != c.want {
			t.Errorf("%v: %q, want %q", c.held, got, c.want)
		}
	}
}

func TestAnInfinityOrNaNIsRefusedWithWhereItIs(t *testing.T) {
	cases := []struct {
		held        any
		path, where string
	}{
		{math.Inf(1), ".", "."},
		{yamltext.Ordered{{Key: "a", Value: yamltext.Ordered{{Key: "b c", Value: []any{0, math.NaN()}}}}}, "", `a["b c"][1]`},
		{[]any{[]any{1}, yamltext.Ordered{{Key: "x", Value: math.Inf(-1)}}}, "items", "items[1].x"},
	}
	for _, c := range cases {
		err := refuseNonFinite(c.held, "f.yaml", c.path, "see it as YAML")
		if !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), "f.yaml: ") ||
			!strings.Contains(err.Error(), " at "+c.where+", and JSON has no infinity or NaN") || errs.HintOf(err) != "see it as YAML" {
			t.Errorf("%s: %v (hint %q)", c.where, err, errs.HintOf(err))
		}
	}
}

func TestFiniteValuesPassHoweverDeep(t *testing.T) {
	var deep any = 1.5
	for range 5000 {
		deep = []any{deep}
	}
	if err := refuseNonFinite(deep, "f", "", ""); err != nil {
		t.Error(err)
	}
}

func TestNothingInAnyDocumentIsNotFound(t *testing.T) {
	steps, err := fieldpaths.Parse("a")
	if err != nil {
		t.Fatal(err)
	}
	without := yamltext.Ordered{{Key: "b", Value: 1}}
	found, err := matchesIn([]any{without, yamltext.Ordered{{Key: "a", Value: 2}}}, steps)
	if err != nil || len(found) != 1 || found[0].Value != 2 {
		t.Errorf("%v, %v", found, err)
	}
	if _, err := matchesIn([]any{without}, steps); !errs.Is(err, errs.NotFound) {
		t.Errorf("%v", err)
	}
}

func TestNothingInAnyFileOfATableIsNotFound(t *testing.T) {
	h := newHarness(t, nil)
	h.run("welcome")
	steps, _ := fieldpaths.Parse("a")
	load := func(string) ([]any, error) { return []any{yamltext.Ordered{{Key: "b", Value: 1}}}, nil }
	err := getTable(h.rt, []string{"x", "y"}, steps, load, render.JSON)
	if !errs.Is(err, errs.NotFound) || err.Error() != "nothing at a in 2 file(s)" {
		t.Errorf("%v", err)
	}
}

func TestACompactLayoutWritesJSONOnOneLine(t *testing.T) {
	h := newHarness(t, nil)
	h.run("welcome")
	h.out.Reset()
	writeDocuments(h.rt, []any{yamltext.Ordered{{Key: "b", Value: []any{1, 2}}}}, layout{compact: true, indent: 2})
	if got := h.out.String(); got != "{\"b\":[1,2]}\n" {
		t.Errorf("%q", got)
	}
}

// Paths -----------------------------------------------------------------------------------

// Each is str(pathlib.Path(given)) in Python 3.13 on POSIX, which is how the Python ldo
// names a file wherever it names one.
func TestAPathIsWrittenAsPathlibWritesIt(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("POSIX paths")
	}
	for given, want := range map[string]string{
		"a.json": "a.json", "./a.json": "a.json", "a//b.json": "a/b.json", "a/./b.json": "a/b.json", "a/": "a", "a/.": "a",
		"": ".", ".": ".", "./": ".", "./-": "-", "..": "..", "../a": "../a", "a/../b": "a/../b", "/": "/", "/a//b/": "/a/b",
		"//a": "//a", "///a": "/a", "//": "//", "-": "-",
	} {
		if got := pathText(given); got != want {
			t.Errorf("%q: %q, want %q", given, got, want)
		}
	}
}

// Each is pathlib.PurePath(name).suffix in Python 3.13.
func TestASuffixIsWhatPathlibTakesItFor(t *testing.T) {
	for name, want := range map[string]string{
		"a.json": ".json", "a.tar.gz": ".gz", ".json": "", "a.": "", "a.json.": "", "..json": ".json", "a": "", "A.JSON": ".JSON",
		"a.b.yaml": ".yaml", ".a.yml": ".yml",
	} {
		if got := pathSuffix(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// A folder's files are in the order pathlib sorts paths: name by name, which is not the
// order of their text (a/ sorts before a-b/, though "/" comes after "-").
func TestFilesUnderAFolderAreSortedNameByName(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"a.json", "a-b/c.json", "a/b.json", ".hidden/d.json", "B.json", "a/b.JSON", "a/.json", "a/c.json."} {
		documentFile(t, folder, name, "{}")
	}
	found, err := filesUnder([]string{folder}, jsonSuffixes)
	var names []string
	for _, path := range found {
		names = append(names, filepath.ToSlash(strings.TrimPrefix(path, folder+string(filepath.Separator))))
	}
	want := []string{".hidden/d.json", "B.json", "a/b.json", "a-b/c.json", "a.json"}
	if runtime.GOOS == "windows" {
		// Windows drops the last dot of a file's name, so a/c.json. is a/c.json there.
		want = []string{".hidden/d.json", "B.json", "a/b.json", "a/c.json", "a-b/c.json", "a.json"}
	}
	if err != nil || !reflect.DeepEqual(names, want) {
		t.Errorf("%q, %v", names, err)
	}
	if _, err := filesUnder([]string{filepath.Join(folder, "a-b")}, yamlSuffixes); err == nil ||
		err.Error() != "no .yaml or .yml files under "+filepath.Join(folder, "a-b") {
		t.Errorf("%v", err)
	}
}

// Each is what Python 3.13 says of bytes(...).decode("utf-8"), word for word.
func TestBytesThatAreNotUTF8AreDescribedAsPythonDescribesThem(t *testing.T) {
	for given, want := range map[string]string{
		"plain é ☃ 😀":        "",
		"{\"a\": \"\xff\"}":  "'utf-8' codec can't decode byte 0xff in position 7: invalid start byte",
		"ab\x80":             "'utf-8' codec can't decode byte 0x80 in position 2: invalid start byte",
		"a\xc3(":             "'utf-8' codec can't decode byte 0xc3 in position 1: invalid continuation byte",
		"a\xc3":              "'utf-8' codec can't decode byte 0xc3 in position 1: unexpected end of data",
		"{\"a\": \"\xe2\x82": "'utf-8' codec can't decode bytes in position 7-8: unexpected end of data",
		"\xe2\x82(":          "'utf-8' codec can't decode bytes in position 0-1: invalid continuation byte",
		"\xe2(\x82":          "'utf-8' codec can't decode byte 0xe2 in position 0: invalid continuation byte",
		"\xed\xa0\x80":       "'utf-8' codec can't decode byte 0xed in position 0: invalid continuation byte",
		"\xe0\x80\x80":       "'utf-8' codec can't decode byte 0xe0 in position 0: invalid continuation byte",
		"\xf0\x9f\x98":       "'utf-8' codec can't decode bytes in position 0-2: unexpected end of data",
		"\xf0\x9f\x98(":      "'utf-8' codec can't decode bytes in position 0-2: invalid continuation byte",
		"\xf4\x90\x80\x80":   "'utf-8' codec can't decode byte 0xf4 in position 0: invalid continuation byte",
		"\xf5\x80\x80\x80":   "'utf-8' codec can't decode byte 0xf5 in position 0: invalid start byte",
		"\xc0\xaf":           "'utf-8' codec can't decode byte 0xc0 in position 0: invalid start byte",
		"ok\xf0":             "'utf-8' codec can't decode byte 0xf0 in position 2: unexpected end of data",
		"\xf0\x80\x80\x80":   "'utf-8' codec can't decode byte 0xf0 in position 0: invalid continuation byte",
		"é\xe2\x82\xac\xff":  "'utf-8' codec can't decode byte 0xff in position 5: invalid start byte",
	} {
		if got := utf8Fault([]byte(given)); got != want {
			t.Errorf("%q: %q, want %q", given, got, want)
		}
	}
}

func TestStdinThatIsNotUTF8IsAnInputError(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "a: \xff\n"
	for _, group := range []string{"json", "yaml"} {
		want := "cannot read stdin: 'utf-8' codec can't decode byte 0xff in position 3: invalid start byte"
		if message, _ := problem(h.fails(1, group, "show")); message != want {
			t.Errorf("%s: %q", group, message)
		}
	}
}

// A build gives a command /dev/null for stdin: a device, and no terminal. The Python ldo
// reads it, and says the input is empty.
func TestADeviceThatIsNoTerminalIsRead(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = null.Close() }()
	if isTerminal(null) {
		t.Fatal(os.DevNull + " was taken for a terminal")
	}
	h := newHarness(t, nil)
	h.run("welcome")
	h.rt.Stdin, h.rt.StdinIsTerminal = null, isTerminal(null)
	if _, err := loadJSON(h.rt, stdinSource, jsonReading{}); err == nil || err.Error() != "the input is empty" {
		t.Errorf("%v", err)
	}
}
