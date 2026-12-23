package copilot

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// brokenAgent is an agent testdata/findings.py wrote, with what the Python ldo finds in it.
type brokenAgent struct {
	Kind     string                     `json:"kind"`
	Store    bool                       `json:"store"`
	Files    map[string]json.RawMessage `json:"files"`
	Findings [][5]string                `json:"findings"`
	Error    string                     `json:"error"`
	Hint     string                     `json:"hint"`
}

func brokenAgents(t *testing.T, path string) []brokenAgent {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unpacked, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, file))
	if err != nil {
		t.Fatal(err)
	}
	var held struct {
		Cases []brokenAgent `json:"cases"`
	}
	if err := json.NewDecoder(unpacked).Decode(&held); err != nil {
		t.Fatal(err)
	}
	return held.Cases
}

// ignoresCase reports whether a folder here takes "Z" and "z" for one file, as Windows and macOS
// do unless told otherwise.
func ignoresCase(t *testing.T) bool {
	t.Helper()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "z"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(folder, "Z"))
	return err == nil
}

// namesClash reports whether two of the agent's files differ in case alone.
func (b brokenAgent) namesClash() bool {
	seen := map[string]bool{}
	for name := range b.Files {
		seen[strings.ToLower(name)] = true
	}
	return len(seen) < len(b.Files)
}

// write writes the agent under folder, as its kind says, and is the path to check.
func (b brokenAgent) write(t *testing.T, folder string) string {
	t.Helper()
	files := copilotfake.Files{}
	for name, held := range b.Files {
		var text string
		var icon []any
		switch {
		case json.Unmarshal(held, &text) == nil:
			files[name] = text
		case json.Unmarshal(held, &icon) == nil:
			files[name] = copilotfake.PNG(uint32(icon[1].(float64)), uint32(icon[2].(float64)), icon[3].(bool))
		default:
			t.Fatalf("%s is neither text nor an icon", name)
		}
		if b.Kind == "folder" && strings.HasPrefix(name, "../") {
			delete(files, name)
		}
	}
	switch b.Kind {
	case "zip":
		return files.Zip(t, filepath.Join(folder, "agent.zip"))
	case "file":
		for name := range files {
			return filepath.Join(files.Folder(t, filepath.Join(folder, "agent")), name)
		}
	}
	return files.Folder(t, filepath.Join(folder, "agent"))
}

// What Validate finds in each agent of testdata/findings.json.gz.b64 is what the Python ldo
// finds, word for word and in its order: agents of every kind, broken in small ways.
func TestAgentsAreCheckedAsThePythonChecksThem(t *testing.T) {
	agents := brokenAgents(t, filepath.Join("testdata", "findings.json.gz.b64"))
	if len(agents) < 800 {
		t.Fatalf("only %d agents", len(agents))
	}
	compareAgents(t, agents)
}

// pathWritten is a path in the folder an agent was written to.
var pathWritten = regexp.MustCompile(`ROOT[^\s:!]*`)

func compareAgents(t *testing.T, agents []brokenAgent) {
	t.Helper()
	wrong := 0
	oneCase := ignoresCase(t)
	for index, agent := range agents {
		if oneCase && agent.Kind == "folder" && agent.namesClash() {
			continue
		}
		folder := t.TempDir()
		found, err := Validate([]string{agent.write(t, folder)}, agent.Store)
		// Only the path is written with forward slashes: a message can hold a backslash of its own.
		rooted := func(text string) string {
			return pathWritten.ReplaceAllStringFunc(strings.ReplaceAll(text, folder, "ROOT"), filepath.ToSlash)
		}
		if agent.Error != "" {
			if err == nil || rooted(err.Error()) != agent.Error || errs.HintOf(err) != agent.Hint {
				t.Errorf("agent %d: %v, want %q", index, err, agent.Error)
			}
			continue
		}
		got := [][5]string{}
		for _, one := range found {
			got = append(got, [5]string{one.Level, rooted(one.File), one.Path, one.Rule, rooted(one.Message)})
		}
		if runtime.GOOS == "windows" {
			// The files of a folder come in another order there, as they do for the Python.
			for _, some := range [][][5]string{got, agent.Findings} {
				slices.SortFunc(some, func(a, b [5]string) int { return slices.Compare(a[:], b[:]) })
			}
		}
		if err != nil || !reflect.DeepEqual(got, agent.Findings) {
			t.Errorf("agent %d (%s, store %t): %v\n%s", index, agent.Kind, agent.Store, err, difference(got, agent.Findings))
			if wrong++; wrong > 20 {
				t.Fatal("and more")
			}
		}
	}
}

// difference is the findings on one side alone.
func difference(got, want [][5]string) string {
	var out strings.Builder
	only := func(mark string, some, others [][5]string) {
		for _, one := range some {
			if !contains(others, one) {
				out.WriteString("  " + mark + " " + strings.Join(one[:], " | ") + "\n")
			}
		}
	}
	only("got ", got, want)
	only("want", want, got)
	if out.Len() == 0 {
		return "  the same findings, in another order"
	}
	return out.String()
}

func contains(findings [][5]string, wanted [5]string) bool {
	for _, one := range findings {
		if one == wanted {
			return true
		}
	}
	return false
}

// textsAndPaths is testdata/texts.json: what the Python ldo says of each text and path.
type textsAndPaths struct {
	Texts []struct {
		Text     string
		Said     [][2]string
		Name     [][2]string
		Numbered bool
		Window   *string
	}
	Paths []struct {
		Base, Path string
		Address    *[3]string
		Found      *string
		Depth      int
		Hidden     bool
	}
}

func readTexts(t *testing.T, path string) textsAndPaths {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var found textsAndPaths
	if err := json.Unmarshal(data, &found); err != nil {
		t.Fatal(err)
	}
	return found
}

// What the store rules say of each text in testdata/texts.json, and what each path there
// names in a package, is what the Python ldo says, letters of every alphabet included.
func TestTextsAndPathsAreReadAsThePythonReadsThem(t *testing.T) {
	compareTexts(t, readTexts(t, filepath.Join("testdata", "texts.json")))
}

func compareTexts(t *testing.T, held textsAndPaths) {
	t.Helper()
	if len(held.Texts) < 500 || len(held.Paths) < 500 {
		t.Fatalf("only %d texts and %d paths", len(held.Texts), len(held.Paths))
	}
	noted := func(check func(fileReport)) [][2]string {
		held := &report{}
		check(held.file("f"))
		found := [][2]string{}
		for _, one := range held.findings {
			found = append(found, [2]string{one.Level, one.Message})
		}
		return found
	}
	for _, want := range held.Texts {
		if got := noted(func(file fileReport) { checkText(file, nil, want.Text, Fail) }); !reflect.DeepEqual(got, want.Said) {
			t.Errorf("%q:\n got %q\nwant %q", want.Text, got, want.Said)
		}
		if got := noted(func(file fileReport) { checkAgentName(file, nil, want.Text) }); !reflect.DeepEqual(got, want.Name) {
			t.Errorf("the name %q:\n got %q\nwant %q", want.Text, got, want.Name)
		}
		if got := numberedName.MatchString(want.Text); got != want.Numbered {
			t.Errorf("%q is a numbered name: %t", want.Text, got)
		}
		if got, has := fixedWindow.find(want.Text); has != (want.Window != nil) || has && got != *want.Window {
			t.Errorf("%q: the window %q", want.Text, got)
		}
	}
	for _, want := range held.Paths {
		if got := splitAddress(want.Path); got.malformed != (want.Address == nil) {
			t.Errorf("%q is malformed: %t, want %q", want.Path, got.malformed, want.Address)
		} else if !got.malformed && [3]string{got.scheme, got.path, got.query} != *want.Address {
			t.Errorf("%q splits into %+v, want %q", want.Path, got, want.Address)
		}
		if got, inside := resolvePath(want.Base, want.Path); inside != (want.Found != nil) || inside && got != *want.Found {
			t.Errorf("%q in %q is %q (%t)", want.Path, want.Base, got, inside)
		}
		if depthOf(want.Path) != want.Depth || hidden(want.Path) != want.Hidden {
			t.Errorf("%q is %d deep, hidden %t; want %d, %t", want.Path, depthOf(want.Path), hidden(want.Path), want.Depth, want.Hidden)
		}
	}
}
