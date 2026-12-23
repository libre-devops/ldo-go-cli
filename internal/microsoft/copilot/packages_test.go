package copilot

import (
	"archive/zip"
	"bytes"
	"hash/crc32"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// seen is a target without the files of its package.
type seen struct {
	kind          kind
	shown, member string
}

func seenIn(t *testing.T, path string) []seen {
	t.Helper()
	targets, err := find(path)
	if err != nil {
		t.Fatal(err)
	}
	found := []seen{}
	for _, one := range targets {
		found = append(found, seen{one.kind, one.bundle.shown, one.member})
	}
	return found
}

// notFoundIn is the Input error that finding what path holds ends in.
func notFoundIn(t *testing.T, path string) string {
	t.Helper()
	found, err := find(path)
	if !errs.Is(err, errs.Input) {
		t.Fatalf("found %v, %v in %s, want an Input error", found, err, path)
	}
	return err.Error()
}

func TestAPathThatHoldsNothingToCheckIsRefused(t *testing.T) {
	folder := folderOf(t, "notes", copilotfake.Files{"notes.yaml": "just: notes\n"})
	if said := notFoundIn(t, filepath.Join(folder, "missing")); !strings.HasSuffix(said, "does not exist") {
		t.Errorf("missing: %s", said)
	}
	if said := notFoundIn(t, folder); said != folder+" holds nothing this checks" {
		t.Errorf("nothing: %s", said)
	}
}

func TestAPackageIsWhatTheFileAtItsRootSays(t *testing.T) {
	for want, files := range map[kind]copilotfake.Files{
		appPackage:   copilotfake.Package(),
		storePackage: {"PackageManifest.yaml": "a: 1\n"},
		skillPackage: {"SKILL.md": copilotfake.Skill},
		unknown:      {"folder/manifest.json": "{}"},
	} {
		zipped := zipOf(t, "agent.zip", files)
		if found := seenIn(t, zipped); !reflect.DeepEqual(found, []seen{{want, zipped, ""}}) {
			t.Errorf("zipped: %v", found)
		}
		if want == unknown {
			continue
		}
		folder := folderOf(t, "agent", files)
		if found := seenIn(t, folder+"/"); !reflect.DeepEqual(found, []seen{{want, folder, ""}}) {
			t.Errorf("a folder: %v", found)
		}
	}
	zipped := zipOf(t, "app.zip", copilotfake.Package())
	targets, err := find(zipped)
	info, _ := os.Stat(zipped)
	if err != nil || !targets[0].bundle.zipped || targets[0].bundle.size != info.Size() || targets[0].bundle.name("manifest.json") != zipped+"!manifest.json" {
		t.Errorf("the zip: %+v, %v", targets, err)
	}
}

func TestAFolderOfAgentsIsSearchedButNotItsHiddenFolders(t *testing.T) {
	folder := t.TempDir()
	copilotfake.Package().Folder(t, filepath.Join(folder, "a", "app"))
	copilotfake.Package().Folder(t, filepath.Join(folder, ".git", "app"))
	copilotfake.Package().Zip(t, filepath.Join(folder, "b.zip"))
	copilotfake.Files{
		"agent.yaml": copilotfake.SecurityCopilot, "inventory.json": `{"agents": []}`, "broken.yaml": "a: [\n", ".hidden.yaml": "Descriptor: {}\n",
	}.Folder(t, folder)
	// A link to nowhere is passed over, as anything that cannot be read is.
	_ = os.Symlink(filepath.Join(folder, "nowhere"), filepath.Join(folder, "gone.yaml"))
	want := []seen{{appPackage, filepath.Join(folder, "a", "app"), ""}, {securityCopilotManifest, folder, "agent.yaml"}, {appPackage, filepath.Join(folder, "b.zip"), ""}}
	if found := seenIn(t, folder); !reflect.DeepEqual(found, want) {
		t.Errorf("found %v", found)
	}
	copilotfake.Files{"c.zip": "not a zip"}.Folder(t, folder)
	if said := notFoundIn(t, folder); said != filepath.Join(folder, "c.zip")+" cannot be read as a zip: File is not a zip file" {
		t.Errorf("a broken zip in it: %s", said)
	}
}

func TestAFolderIsSearchedOnlySoDeep(t *testing.T) {
	folder := t.TempDir()
	copilotfake.Package().Folder(t, filepath.Join(folder, "a", "b", "app"))
	if found := seenIn(t, folder); len(found) != 1 {
		t.Errorf("found %v", found)
	}
	lowered(t, &maxSearch, 1)
	notFoundIn(t, folder)
}

func TestAFolderThatCannotBeListedIsSaid(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("permissions are not kept here")
	}
	folder := folderOf(t, "agents", copilotfake.Files{"inside/x": "x"})
	closed := filepath.Join(folder, "inside")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(closed, 0o755) }()
	if said := notFoundIn(t, folder); !strings.HasPrefix(said, "cannot read "+closed+": ") || !strings.Contains(said, "Permission denied") {
		t.Errorf("said %s", said)
	}
}

func TestAPackagesManifestNamedAloneIsItsPackage(t *testing.T) {
	folder := folderOf(t, "app", copilotfake.Package())
	if found := seenIn(t, filepath.Join(folder, "manifest.json")); !reflect.DeepEqual(found, []seen{{appPackage, folder, ""}}) {
		t.Errorf("found %v", found)
	}
}

func TestAFileIsWhatItsKeysSay(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		want kind
	}{
		"agent.yaml": {"Descriptor:\n  Name: X\n", securityCopilotManifest}, "agent.json": {`{"Descriptor": {}}`, securityCopilotManifest},
		"declarativeAgent.json": {`{"version": "v1.9", "name": "x"}`, declarativeAgentFile},
		"plugin.json":           {`{"schema_version": "v2.4", "namespace": "x"}`, apiPluginFile},
		"other.json":            {`{"manifestVersion": "1.25"}`, appManifestFile}, "list.json": {"[1, 2]", unknown}, "broken.json": {"{", unknown},
		"binary.json": {"\xff\xfe\x00", unknown}, "notes.txt": {"text", unknown}, "plain.json": {`{"version": "1.0"}`, unknown},
	} {
		path := filepath.Join(folderOf(t, "files", copilotfake.Files{name: tc.text}), name)
		targets, err := find(path)
		if err != nil || targets[0].kind != tc.want || targets[0].member != name || string(targets[0].bundle.data(name)) != tc.text {
			t.Errorf("%s: %+v, %v", name, targets, err)
		}
	}
}

func TestAFileTooBigIsLeftUnread(t *testing.T) {
	lowered(t, &maxFile, 10)
	files := copilotfake.Files{"SKILL.md": "small", "big.txt": strings.Repeat("x", 20)}
	for name, path := range map[string]string{"folder": folderOf(t, "app", files), "zip": zipOf(t, "app.zip", files)} {
		targets, err := find(path)
		if err != nil {
			t.Fatal(err)
		}
		if found := targets[0].bundle; !reflect.DeepEqual(found.skipped, []skipped{{"big.txt", 20}}) || found.has("big.txt") {
			t.Errorf("%s: %+v", name, found)
		}
	}
	huge := filepath.Join(folderOf(t, "files", copilotfake.Files{"huge.json": files["big.txt"]}), "huge.json")
	if said := notFoundIn(t, huge); said != huge+" is too big to check" {
		t.Errorf("said %s", said)
	}
}

func TestABundleReadsItsFilesAsTextAndByFolder(t *testing.T) {
	held := newBundle("app")
	for _, file := range []member{{"a/b.md", []byte("\ufeffhi")}, {"a/c/d.md", []byte("x")}, {"e.md", []byte("\xff")}} {
		held.add(file.path, file.data)
	}
	if text, err := held.text("a/b.md"); text != "hi" || err != nil {
		t.Errorf("text %q, %v", text, err)
	}
	if found := held.under("a"); !reflect.DeepEqual(found, []member{{"b.md", []byte("\ufeffhi")}, {"c/d.md", []byte("x")}}) {
		t.Errorf("under a: %v", found)
	}
	if len(held.under("")) != 3 || held.name("a/b.md") != filepath.Join("app", "a", "b.md") || held.name("") != "app" || held.data("x") != nil {
		t.Error("the bundle whole")
	}
	if _, err := held.text("e.md"); err == nil || err.Error() != filepath.Join("app", "e.md")+" is not UTF-8 text" {
		t.Errorf("not text: %v", err)
	}
}

func TestADocumentIsOneJSONOrYAMLDocument(t *testing.T) {
	if found, err := load("a.yaml", "a: 1\n"); err != nil || !objectOf(found).Has("a") {
		t.Errorf("read %v, %v", found, err)
	}
	for text, want := range map[string]string{
		"a.json {":                 "it is not JSON: Expecting property name enclosed in double quotes: line 1 column 2 (char 1)",
		"a.yaml a: 1\n---\nb: 2\n": "it does not hold one YAML document",
	} {
		name, held, _ := strings.Cut(text, " ")
		if _, err := load(name, held); err == nil || err.Error() != want {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Zips, which may hold anything --------------------------------------------------------------

// zipped is a zip with one file, its headers as change leaves them.
func zipped(t *testing.T, data string, change func(*zip.FileHeader)) string {
	t.Helper()
	header := &zip.FileHeader{Name: "manifest.json", Method: zip.Store, CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data))}
	header.CRC32 = crc32.ChecksumIEEE([]byte(data))
	change(header)
	var packed bytes.Buffer
	archive := zip.NewWriter(&packed)
	file, err := archive.CreateRaw(header)
	if err == nil {
		_, err = file.Write([]byte(data))
	}
	if err != nil || archive.Close() != nil {
		t.Fatal(err)
	}
	return filepath.Join(folderOf(t, "zips", copilotfake.Files{"a.zip": packed.String()}), "a.zip")
}

func TestAZipThatIsNotWhatItSaysIsRefused(t *testing.T) {
	const wrongSum, wrongSize = "manifest.json does not match its checksum", "manifest.json is not the size it says it is"
	for name, tc := range map[string]struct {
		change func(*zip.FileHeader)
		want   string
	}{
		"its sum":            {func(h *zip.FileHeader) { h.CRC32++ }, wrongSum},
		"no sum":             {func(h *zip.FileHeader) { h.CRC32 = 0 }, wrongSum},
		"longer than it is":  {func(h *zip.FileHeader) { h.UncompressedSize64 = 1 }, wrongSize},
		"shorter than it is": {func(h *zip.FileHeader) { h.UncompressedSize64 = 100 }, wrongSize},
		"nothing in it":      {func(h *zip.FileHeader) { h.UncompressedSize64 = 0 }, wrongSize},
		"cut short":          {func(h *zip.FileHeader) { h.Method = zip.Deflate }, wrongSize},
		"encrypted":          {func(h *zip.FileHeader) { h.Flags = encryptedFlag }, "manifest.json is encrypted"},
		"another method":     {func(h *zip.FileHeader) { h.Method = 14 }, "manifest.json is compressed with method 14, which this does not read"},
		"a name of no text":  {func(h *zip.FileHeader) { h.Name, h.Flags = "\xff.json", 0x800 }, "a file's name in it is not UTF-8"},
	} {
		path := zipped(t, "{}", tc.change)
		if said := notFoundIn(t, path); said != path+" cannot be read as a zip: "+tc.want {
			t.Errorf("%s: %s", name, said)
		}
		// Publishing one says the same.
		if _, err := ReadPackage(path); err == nil || err.Error() != path+" cannot be read as a zip: "+tc.want {
			t.Errorf("%s, to publish: %v", name, err)
		}
	}
	path := zipped(t, "\xff\xff\xff\xff", func(h *zip.FileHeader) { h.Method = zip.Deflate })
	if said := notFoundIn(t, path); said != path+" cannot be read as a zip: manifest.json cannot be unpacked" {
		t.Errorf("not deflated: %s", said)
	}
	path = filepath.Join(folderOf(t, "zips", copilotfake.Files{"a.zip": "not a zip"}), "a.zip")
	if said := notFoundIn(t, path); said != path+" cannot be read as a zip: File is not a zip file" {
		t.Errorf("not a zip: %s", said)
	}
}

func TestAPackagesOwnManifestTooBigToReadIsSaidToBe(t *testing.T) {
	lowered(t, &maxFile, 10)
	for name, files := range map[string]copilotfake.Files{appManifest: copilotfake.Package(), storeManifest: storePackageFiles()} {
		folder, archive := folderOf(t, "app", files), zipOf(t, "app.zip", files)
		// The kind of a package is told by a file that was read, so the zip's is not known.
		for path, want := range map[string]string{folder: filepath.Join(folder, name) + " is too big to check", archive: "is not an app package"} {
			found := validated(t, false, path)
			if len(found) == 0 || found[0].Level != Fail || !strings.HasPrefix(found[0].Message, want) {
				t.Errorf("%s in %s: %+v", name, path, found)
			}
		}
	}
}

func TestAZipThatUnpacksToTooMuchIsRefused(t *testing.T) {
	if maxUnpacked != 256<<20 {
		t.Errorf("the limit is %d", maxUnpacked)
	}
	lowered(t, &maxUnpacked, 5<<20)
	files := copilotfake.Files{"a": strings.Repeat("a", 3<<20), "b": strings.Repeat("b", 3<<20)}
	path := zipOf(t, "bomb.zip", files)
	_, toCheck := find(path)
	_, toPublish := ReadPackage(path)
	for _, err := range []error{toCheck, toPublish} {
		if !errs.Is(err, errs.Input) || err.Error() != path+" is too big to check" || errs.HintOf(err) != "it unpacks to more than 5 MB" {
			t.Errorf("%v, hint %q", err, errs.HintOf(err))
		}
	}
	delete(files, "b")
	seenIn(t, zipOf(t, "fine.zip", files))
}

func TestAZipsPathsAreOnlyNames(t *testing.T) {
	files := copilotfake.Package().With(copilotfake.Files{"../../up.txt": "x", "/root.txt": "x", `..\back.txt`: "x"})
	path := zipOf(t, "app.zip", files)
	said := ""
	for _, one := range validated(t, false, path) {
		said += one.File + ": " + one.Message + "\n"
	}
	for _, name := range []string{"../../up.txt", "/root.txt", `..\back.txt`} {
		if !strings.Contains(said, name) {
			t.Errorf("%s is not told of in:\n%s", name, said)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "..", "..", "up.txt")); err == nil {
		t.Error("a file was written")
	}
}

func TestANameThatIsNotUTF8IsReadInTheOldCharacterSet(t *testing.T) {
	path := zipped(t, "x", func(h *zip.FileHeader) { h.Name = "caf\x82\xe1.txt\x00.exe" })
	targets, err := find(path)
	if err != nil || !targets[0].bundle.has("café"+"ß.txt") {
		t.Errorf("read %+v, %v", targets, err)
	}
}

func TestADocumentOfAliasesInAliasesIsNotExpanded(t *testing.T) {
	var laughs strings.Builder
	laughs.WriteString("Descriptor: {Name: x, Description: y, DisplayName: z}\na0: &a0 [x, x]\n")
	for level := 1; level < 40; level++ {
		laughs.WriteString(strings.NewReplacer("N", string(rune('0'+level/10))+string(rune('0'+level%10)), "M", previous(level)).Replace("aN: &aN [*aM, *aM]\n"))
	}
	path := filepath.Join(folderOf(t, "files", copilotfake.Files{"agent.yaml": laughs.String()}), "agent.yaml")
	if found, err := Validate([]string{path}, true); err != nil || len(found) == 0 {
		t.Errorf("found %d, %v", len(found), err)
	}
}

func previous(level int) string {
	if level == 1 {
		return "0"
	}
	return string(rune('0'+(level-1)/10)) + string(rune('0'+(level-1)%10))
}
