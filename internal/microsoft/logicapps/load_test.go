package logicapps

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// What Load makes of a file as it is written: each expectation is what the Python ldo's
// load gives for the same bytes.

func definitionFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const unknownFunction = `"triggers": {"t": {"type": "Request"}},` + "\n" +
	`  "actions": {"A": {"type": "Compose", "inputs": "@nope(1)"}}`

func TestEveryLineEndingIsALineFeedInADocumentsText(t *testing.T) {
	want := "{\n  " + unknownFunction + "\n}\n"
	for name, ending := range map[string]string{"windows": "\r\n", "old mac": "\r", "unix": "\n"} {
		text := "{" + ending + "  " + lineEndings(unknownFunction, ending) + ending + "}" + ending
		document, err := Load(definitionFile(t, "router.json", text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if document.Text != want {
			t.Errorf("%s: text = %q", name, document.Text)
		}
		found := Check(document, CheckOptions{})
		if len(found) != 1 || found[0].Line != 3 || found[0].Column != 50 || found[0].Rule != "expression-unknown-function" {
			t.Errorf("%s: %+v", name, found)
		}
	}
}

// lineEndings is text with each line feed as ending.
func lineEndings(text, ending string) string {
	changed := ""
	for _, char := range text {
		if char == '\n' {
			changed += ending
		} else {
			changed += string(char)
		}
	}
	return changed
}

func TestWhereTextIsNotJSONIsCountedWithLineFeeds(t *testing.T) {
	path := definitionFile(t, "router.json", "{\r\n  \"triggers\": {},\r\n  \"actions\": {,}\r\n}\r\n")
	_, err := Load(path)
	want := "Logic App definition " + path + " is not JSON: Expecting property name enclosed in double quotes: line 3 column 15 (char 34)"
	if !errs.Is(err, errs.Input) || err.Error() != want {
		t.Errorf("%v", err)
	}
}

func TestAByteOrderMarkIsPassedOverAndAFileEndingInsideOneIsEmpty(t *testing.T) {
	document, err := Load(definitionFile(t, "router.json", "\xef\xbb\xbf{"+unknownFunction+"}"))
	if err != nil {
		t.Fatal(err)
	}
	if found := Check(document, CheckOptions{}); len(found) != 1 || found[0].Line != 2 || found[0].Column != 50 {
		t.Errorf("%+v", found)
	}
	path := definitionFile(t, "router.json", "\xef\xbb")
	if _, err := Load(path); !errs.Is(err, errs.Input) || err.Error() != "Logic App definition "+path+" is empty" {
		t.Errorf("%v", err)
	}
}

func TestAFileThatIsNotUTF8IsPythonsOwnError(t *testing.T) {
	path := definitionFile(t, "router.json", `{"triggers": {}, "actions": {"A": {"type": "Compose", "inputs": "caf`+"\xe9"+`"}}}`)
	_, err := Load(path)
	var fault *Unhandled
	if !errors.As(err, &fault) || fault.Exception != "UnicodeDecodeError" ||
		fault.Message != "'utf-8' codec can't decode byte 0xe9 in position 68: invalid continuation byte" {
		t.Errorf("%v", err)
	}
	if errs.As(err) != nil {
		t.Error("the Python does not catch it, so it is no error of the tool's own kinds")
	}
}

func TestAFolderIsRefusedInPythonsWords(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has error numbers and words of its own")
	}
	folder := t.TempDir()
	_, err := Load(folder)
	if want := "cannot read " + folder + ": [Errno 21] Is a directory: '" + folder + "'"; !errs.Is(err, errs.Input) || err.Error() != want {
		t.Errorf("%v", err)
	}
}
