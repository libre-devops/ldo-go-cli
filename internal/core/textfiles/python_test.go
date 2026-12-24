package textfiles

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Each is what Python 3.13 gives for Path.read_text(encoding="utf-8-sig") of a file
// holding the bytes: its text, or the words of its UnicodeDecodeError.
func TestBytesAreDecodedAsPythonReadsATextFile(t *testing.T) {
	cases := []struct{ data, text, fault string }{
		{"", "", ""},
		{"{\"a\": 1}\n", "{\"a\": 1}\n", ""},
		{"\xef\xbb\xbf{\"a\": 1}", "{\"a\": 1}", ""},
		{"\xef\xbb\xbf", "", ""},
		{"\xef\xbb\xbf\xef\xbb\xbf{}", "\ufeff{}", ""},
		{"\xef\xbb", "", ""},
		{"\xef", "", ""},
		{"\xef\xbbx", "", "'utf-8' codec can't decode bytes in position 0-1: invalid continuation byte"},
		{"a\rb\r\nc\n\rd\r", "a\nb\nc\n\nd\n", ""},
		{"\r\r\n\n", "\n\n\n", ""},
		{"caf\xc3\xa9 \xe2\x98\x83\r\n", "café ☃\n", ""},
		{"\xef\xbb\xbf{\"a\": \"\xff\"}", "", "'utf-8' codec can't decode byte 0xff in position 7: invalid start byte"},
		{"{\"a\":\r\n \"\xe9x\"}", "", "'utf-8' codec can't decode byte 0xe9 in position 9: invalid continuation byte"},
		{"\xef\xbb\xbfab\xe2\x82", "", "'utf-8' codec can't decode bytes in position 2-3: unexpected end of data"},
		{"\xff", "", "'utf-8' codec can't decode byte 0xff in position 0: invalid start byte"},
		{"a\xc3(", "", "'utf-8' codec can't decode byte 0xc3 in position 1: invalid continuation byte"},
		{"a\xc3", "", "'utf-8' codec can't decode byte 0xc3 in position 1: unexpected end of data"},
		{"\xe2(\x82", "", "'utf-8' codec can't decode byte 0xe2 in position 0: invalid continuation byte"},
		{"\xed\xa0\x80", "", "'utf-8' codec can't decode byte 0xed in position 0: invalid continuation byte"},
		{"\xf0\x9f\x98", "", "'utf-8' codec can't decode bytes in position 0-2: unexpected end of data"},
		{"\xf0\x9f\x98(", "", "'utf-8' codec can't decode bytes in position 0-2: invalid continuation byte"},
		{"\xf4\x90\x80\x80", "", "'utf-8' codec can't decode byte 0xf4 in position 0: invalid continuation byte"},
		{"\xc0\xaf", "", "'utf-8' codec can't decode byte 0xc0 in position 0: invalid start byte"},
		{"ok\xf0", "", "'utf-8' codec can't decode byte 0xf0 in position 2: unexpected end of data"},
	}
	for _, test := range cases {
		text, fault := Decode([]byte(test.data))
		if text != test.text || fault != test.fault {
			t.Errorf("%q: %q, %q, want %q, %q", test.data, text, fault, test.text, test.fault)
		}
	}
}

// Each is what Python gives for the bytes with decode("utf-8", "replace").
func TestEachPartThatIsNotUTF8IsOneMarkInItsPlace(t *testing.T) {
	for data, want := range map[string]string{
		"": "", "plain \u2502": "plain \u2502",
		"caf\xe9 x":                        "caf\ufffd x",
		"\xff\xfe\xfd":                     "\ufffd\ufffd\ufffd",
		"\xe2\x82 \xe2\x82":                "\ufffd \ufffd",
		"\xf0\x9f\xa6":                     "\ufffd",
		"\xed\xa0\x80":                     "\ufffd\ufffd\ufffd",
		"\xe2(\x82":                        "\ufffd(\ufffd",
		"\xc3\xa9\xc0\xaf":                 "\u00e9\ufffd\ufffd",
		"\xf0\x9f\xa6\x84\xf4\x90\x80\x80": "\U0001f984\ufffd\ufffd\ufffd\ufffd",
	} {
		if got := Readable(data); got != want {
			t.Errorf("%q: %q, want %q", data, got, want)
		}
	}
}

func TestAnOperatingSystemErrorIsWordedAsPythonWordsOne(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has error numbers and words of its own")
	}
	folder := t.TempDir()
	file := filepath.Join(folder, "a.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := os.ReadFile(folder)
	if got, want := OSFault(err, folder), "[Errno 21] Is a directory: '"+folder+"'"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	inside := filepath.Join(file, "x")
	_, err = os.ReadFile(inside)
	if got, want := OSFault(err, inside), "[Errno 20] Not a directory: '"+inside+"'"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	missing := filepath.Join(folder, "it's.json")
	_, err = os.ReadFile(missing)
	if got, want := OSFault(err, missing), `[Errno 2] No such file or directory: "`+missing+`"`; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestAnErrorThatIsNotTheSystemsKeepsItsOwnWords(t *testing.T) {
	if got := OSFault(errors.New("unexpected EOF"), "a.json"); got != "unexpected EOF" {
		t.Errorf("%q", got)
	}
	wrapped := &os.PathError{Op: "read", Path: "a.json", Err: errors.New("short read")}
	if got := OSFault(wrapped, "a.json"); got != "short read" {
		t.Errorf("%q", got)
	}
}
