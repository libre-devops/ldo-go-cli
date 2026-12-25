package keychain

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/secretcommand"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/keychainfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

func installed(string) (string, error) { return "/usr/bin/secret-tool", nil }

func onWindows(api *keychainfake.CredentialManager) Store {
	return Open(Options{GOOS: "windows", Credentials: api})
}

func onMac(command process.Runner) Store { return Open(Options{GOOS: "darwin", Runner: command}) }

func onLinux(command process.Runner) Store {
	return Open(Options{GOOS: "linux", Runner: command, LookPath: installed})
}

// system is one operating system's store over its fake: kept is how many entries it holds.
type system struct {
	store Store
	kept  func() int
	calls func() []keychainfake.Call
}

// each is every system's store, new.
func each() map[string]system {
	api, security, tool := &keychainfake.CredentialManager{}, &keychainfake.Security{}, &keychainfake.SecretTool{}
	return map[string]system{
		"windows": {onWindows(api), func() int { return len(api.Kept) }, func() []keychainfake.Call { return nil }},
		"macos":   {onMac(security), func() int { return len(security.Kept) }, func() []keychainfake.Call { return security.Calls }},
		"linux":   {onLinux(tool), func() int { return len(tool.Kept) }, func() []keychainfake.Call { return tool.Calls }},
	}
}

// shared is the shared cases of one kind.
func shared(t *testing.T, kind string) []yamltext.Ordered {
	t.Helper()
	var found []yamltext.Ordered
	for _, item := range sharedcases.Cases(t, "keychain") {
		if sharedcases.Text(item, "kind") == kind {
			found = append(found, item)
		}
	}
	if len(found) == 0 {
		t.Fatalf("no shared cases of kind %s", kind)
	}
	return found
}

func mustSave(t *testing.T, store Store, name, secret string) {
	t.Helper()
	if err := store.Save(name, secret); err != nil {
		t.Fatalf("saving %s: %v", name, err)
	}
}

func loads(t *testing.T, store Store, name, want string) {
	t.Helper()
	if got, found, err := store.Load(name); got != want || !found || err != nil {
		t.Errorf("%s: loaded %q %v %v, want %q", store.Title(), got, found, err, want)
	}
}

func has(t *testing.T, err error, kind errs.Kind, wanted ...string) {
	t.Helper()
	if !errs.Is(err, kind) {
		t.Fatalf("got %v, want an error of kind %v", err, kind)
	}
	for _, want := range wanted {
		if said := err.Error() + " | " + errs.HintOf(err); !strings.Contains(said, want) {
			t.Errorf("missing %q in %s", want, said)
		}
	}
}

// What the three tools share ----------------------------------------------------------

func TestEveryToolWritesASecretTheSameWay(t *testing.T) {
	for _, item := range shared(t, "save") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			secret := sharedcases.Text(item, "value")
			api := &keychainfake.CredentialManager{}
			mustSave(t, onWindows(api), "snow-dev", secret)
			loads(t, onWindows(api), "snow-dev", secret)
			if entry := api.Kept["ldo:snow-dev"]; len(api.Kept) != 1 || entry.User != "snow-dev" ||
				hex.EncodeToString(entry.Blob) != sharedcases.Text(item, "windows") {
				t.Errorf("Windows keeps %v", api.Kept)
			}
			security := &keychainfake.Security{}
			mustSave(t, onMac(security), "snow-dev", secret)
			loads(t, onMac(security), "snow-dev", secret)
			line := strings.Replace(sharedcases.Text(item, "macos"), "SERVICE", Service, 1) + "\n"
			if call := security.Calls[0]; !slices.Equal(call.Args, []string{"-i"}) || string(call.Stdin) != line {
				t.Errorf("security was run with %v and read %q, want %q", call.Args, call.Stdin, line)
			}
			tool := &keychainfake.SecretTool{}
			mustSave(t, onLinux(tool), "snow-dev", secret)
			loads(t, onLinux(tool), "snow-dev", secret)
			args := []string{"store", "--label=ldo: snow-dev", "service", "ldo", "username", "snow-dev"}
			if call := tool.Calls[0]; !slices.Equal(call.Args, args) || hex.EncodeToString(call.Stdin) != sharedcases.Text(item, "linux") {
				t.Errorf("secret-tool was run with %v and read %x", call.Args, call.Stdin)
			}
		})
	}
}

// answers is a command that ends as it says, for every run.
type answers func(args []string) process.Result

func (a answers) Run(_ context.Context, request process.Request) (process.Result, error) {
	return a(request.Args), nil
}

func TestEveryToolReadsWhatSecurityShowsTheSameWay(t *testing.T) {
	for _, item := range shared(t, "macos-read") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			shown, details := sharedcases.Text(item, "shown"), sharedcases.Text(item, "details")
			var asked []string
			store := onMac(answers(func(args []string) process.Result {
				last := args[len(args)-1]
				asked = append(asked, last)
				if last == "-w" {
					return process.Result{Stdout: shown + "\n"}
				}
				return process.Result{Stdout: "keychain: x\n", Stderr: details + "\n"}
			}))
			got, found, err := store.Load("snow-dev")
			if want, _ := item.Get("value"); want == nil {
				has(t, err, errs.Auth, "is not text")
				if strings.Contains(err.Error(), shown) {
					t.Errorf("the secret is in the error: %v", err)
				}
			} else if got != want || !found || err != nil {
				t.Errorf("read %q %v %v, want %q", got, found, err, want)
			}
			want := []string{"-w"}
			if held, _ := item.Get("details"); held != nil {
				want = append(want, "-g")
			}
			if !slices.Equal(asked, want) {
				t.Errorf("asked with %v, want %v", asked, want)
			}
		})
	}
}

func TestWhatWouldBeCutShortIsRefusedBeforeItIsSent(t *testing.T) {
	for _, item := range shared(t, "length") {
		repeat := sharedcases.Text(item, "repeat")
		for name, on := range each() {
			held, _ := item.Get(name)
			most, _ := value.Float(held)
			longest := strings.Repeat(repeat, int(most))
			mustSave(t, on.store, strings.Repeat("a", 64), longest) // the longest name as well
			loads(t, on.store, strings.Repeat("a", 64), longest)
			before := len(on.calls())
			has(t, on.store.Save("snow-dev", longest+repeat), errs.Input, "too long for "+on.store.Title())
			if on.kept() != 1 || len(on.calls()) != before {
				t.Errorf("%s: something was sent", name)
			}
		}
	}
}

func TestANameIsSafeWhereverItGoes(t *testing.T) {
	for _, item := range shared(t, "name") {
		name := sharedcases.Text(item, "value")
		ok, _ := item.Get("ok")
		if IsName(name) != ok {
			t.Errorf("IsName(%q) is %v", name, IsName(name))
		}
		if ok == true {
			continue
		}
		for _, on := range each() {
			_, _, loadErr := on.store.Load(name)
			_, deleteErr := on.store.Delete(name)
			for _, err := range []error{loadErr, deleteErr, on.store.Save(name, "s")} {
				has(t, err, errs.Input, "a secret's name is")
			}
			if len(on.calls()) > 0 {
				t.Errorf("%q reached a command", name)
			}
		}
	}
}

func TestEveryToolChangesACredentialUnderTheSameLock(t *testing.T) {
	for _, item := range shared(t, "windows-turn") {
		api := &keychainfake.CredentialManager{}
		lock := strings.Replace(sharedcases.Text(item, "value"), "SERVICE", Service, 1)
		mustSave(t, onWindows(api), "snow-dev", "p4ss")
		for _, want := range []bool{true, false} {
			if removed, err := onWindows(api).Delete("snow-dev"); removed != want || err != nil {
				t.Errorf("removed %v %v, want %v", removed, err, want)
			}
		}
		want := [][2]string{{"write", lock}, {"settle", lock}, {"read", lock}, {"delete", lock}, {"settle", lock}, {"read", lock}, {"delete", lock}}
		if !slices.Equal(api.Calls, want) {
			t.Errorf("called %q, want %q", api.Calls, want)
		}
		// Reading needs no turn, and one that fails is given up.
		api.Calls = nil
		_, _, _ = onWindows(api).Load("snow-dev")
		api.Broken = true
		has(t, onWindows(api).Save("snow-dev", "p4ss"), errs.Auth, "logon session")
		_, _, _ = onWindows(api).Load("snow-dev")
		if want := [][2]string{{"read", ""}, {"write", lock}, {"read", ""}}; !slices.Equal(api.Calls, want) {
			t.Errorf("called %q, want %q", api.Calls, want)
		}
	}
}

func TestEveryToolChangesACredentialAgainUntilWindowsHasIt(t *testing.T) {
	for _, item := range shared(t, "windows-turn") {
		held, _ := item.Get("tries")
		most, _ := value.Float(held)
		tries := int(most)
		count := func(api *keychainfake.CredentialManager, call string) int {
			made := 0
			for _, each := range api.Calls {
				if each[0] == call {
					made++
				}
			}
			return made
		}
		api := &keychainfake.CredentialManager{MixesUp: tries - 1}
		store := onWindows(api)
		mustSave(t, store, "snow-dev", "p4ss")
		loads(t, store, "snow-dev", "p4ss")
		api.MixesUp = tries - 1
		if removed, err := store.Delete("snow-dev"); !removed || err != nil {
			t.Errorf("removed %v %v", removed, err)
		}
		if _, found, err := store.Load("snow-dev"); found || err != nil {
			t.Errorf("still there: %v", err)
		}
		if writes, deletes := count(api, "write"), count(api, "delete"); writes != tries || deletes != tries {
			t.Errorf("%d writes and %d deletes, want %d", writes, deletes, tries)
		}
		// It does not try for ever, and says so.
		api.MixesUp = tries
		has(t, store.Save("snow-dev", "p4ss"), errs.Auth, "did not keep the secret")
		mustSave(t, store, "snow-dev", "p4ss")
		api.MixesUp = tries
		removed, err := store.Delete("snow-dev")
		if has(t, err, errs.Auth, `still has a secret called "snow-dev"`); removed {
			t.Error("it says it was removed")
		}
	}
}

// Each store --------------------------------------------------------------------------

func TestASecretIsReplacedAndRemoved(t *testing.T) {
	for _, on := range each() {
		if _, found, err := on.store.Load("snow-dev"); found || err != nil {
			t.Errorf("%s: an empty store has one: %v", on.store.Title(), err)
		}
		mustSave(t, on.store, "snow-dev", "the last one, which was longer")
		mustSave(t, on.store, "snow-dev", "p4ss")
		mustSave(t, on.store, "other", "kept")
		loads(t, on.store, "snow-dev", "p4ss")
		for _, want := range []bool{true, false} {
			if removed, err := on.store.Delete("snow-dev"); removed != want || err != nil {
				t.Errorf("%s: removed %v %v, want %v", on.store.Title(), removed, err, want)
			}
		}
		if _, found, _ := on.store.Load("snow-dev"); found {
			t.Errorf("%s: still there", on.store.Title())
		}
		loads(t, on.store, "other", "kept")
	}
}

// anyText is random text of characters that could go wrong.
func anyText(chosen *rand.Rand) string {
	alphabet := []rune("пароль密码😀\u200b\u2028\ufeff\uffff")
	for code := rune(1); code < 0x180; code++ {
		alphabet = append(alphabet, code)
	}
	text := make([]rune, 1+chosen.IntN(40))
	for at := range text {
		text[at] = alphabet[chosen.IntN(len(alphabet))]
	}
	return string(text)
}

func TestAnyTextComesBackExactly(t *testing.T) {
	chosen := rand.New(rand.NewPCG(2026, 1225))
	for _, on := range each() {
		for range 400 {
			secret := anyText(chosen)
			mustSave(t, on.store, "snow-dev", secret)
			loads(t, on.store, "snow-dev", secret)
		}
	}
}

func TestWhatAStoreWouldNotGiveBackIsRefused(t *testing.T) {
	for secret, why := range map[string]string{"": "empty", "p4ss\x00word": "null character", "p4ss\xe4": "is not text"} {
		for _, on := range each() {
			err := on.store.Save("snow-dev", secret)
			has(t, err, errs.Input, why)
			if strings.Contains(err.Error(), "p4ss") || on.kept() > 0 {
				t.Errorf("%s: %v", on.store.Title(), err)
			}
		}
	}
}

func TestASecretIsNeverAnArgumentOrInALog(t *testing.T) {
	logged := &strings.Builder{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(before)
	for _, on := range each() {
		for _, item := range shared(t, "save") {
			secret := sharedcases.Text(item, "value")
			mustSave(t, on.store, "snow-dev", secret)
			loads(t, on.store, "snow-dev", secret)
			for _, form := range []string{secret, hex.EncodeToString([]byte(secret))} {
				if len(form) > 2 && strings.Contains(logged.String(), form) {
					t.Errorf("logged %q", form)
				}
				for _, call := range on.calls() {
					if form != "-w" && slices.Contains(call.Args, form) {
						t.Errorf("an argument is %q", form)
					}
				}
			}
		}
	}
	if said := logged.String(); !strings.Contains(said, "running secret-tool") || strings.Contains(said, "snow-dev") {
		t.Errorf("the log says %s", said)
	}
}

func TestAStoreThatKeepsSomethingElseIsAnError(t *testing.T) {
	err := onWindows(&keychainfake.CredentialManager{Forgets: true}).Save("snow-dev", "p4ss-word")
	has(t, err, errs.Auth, "did not keep the secret as it was given", "secret delete snow-dev")
	if strings.Contains(err.Error()+errs.HintOf(err), "p4ss-word") {
		t.Errorf("the secret is in the error: %v", err)
	}
}

func TestASecondEntryOfTheSameNameIsNotLeftUnsaid(t *testing.T) {
	store := onWindows(&keychainfake.CredentialManager{Undeletes: true})
	mustSave(t, store, "snow-dev", "p4ss-word")
	_, err := store.Delete("snow-dev")
	has(t, err, errs.Auth, `still has a secret called "snow-dev"`, "run the same again")
}

func TestWhatIsNotTextIsRefusedAndNotShown(t *testing.T) {
	api := &keychainfake.CredentialManager{Kept: map[string]keychainfake.Entry{
		"ldo:odd":     {Blob: []byte("abc")},                  // UTF-16 is never an odd number of bytes
		"ldo:half":    {Blob: []byte{0x61, 0, 0x3d, 0xd8}},    // half a surrogate pair
		"ldo:nothing": {Blob: nil},                            // an entry with no secret
		"ldo:twice":   {Blob: []byte{0xfd, 0xff, 0xfd, 0xff}}, // U+FFFD itself is text
	}}
	for _, name := range []string{"odd", "half"} {
		_, _, err := onWindows(api).Load(name)
		has(t, err, errs.Auth, strconv.Quote(name)+" is not text")
		if strings.Contains(err.Error(), "abc") {
			t.Errorf("the secret is in the error: %v", err)
		}
	}
	loads(t, onWindows(api), "twice", "\ufffd\ufffd")
	if _, found, err := onWindows(api).Load("nothing"); found || err != nil {
		t.Errorf("%v %v", found, err)
	}
	tool := &keychainfake.SecretTool{Kept: map[string][]byte{"service ldo username odd": []byte("abc\xff")}}
	_, _, err := onLinux(tool).Load("odd")
	has(t, err, errs.Auth, `"odd" is not text`)
}

func TestAnEntryAddedToTheMacKeychainByHandIsReadAndReplaced(t *testing.T) {
	security := &keychainfake.Security{Kept: map[string][]byte{"ldo by-hand": []byte("pässwörd")}}
	store := onMac(security)
	loads(t, store, "by-hand", "pässwörd")
	mustSave(t, store, "by-hand", "another")
	if len(security.Kept) != 1 || string(security.Kept["ldo by-hand"]) != "another" {
		t.Errorf("%q", security.Kept)
	}
}

// When it cannot be reached ------------------------------------------------------------

func TestAStoreOutOfReachSaysWhyAndNeverShowsTheSecret(t *testing.T) {
	broken := map[string]Store{
		"logon session":        onWindows(&keychainfake.CredentialManager{Broken: true}),
		"it is locked":         onMac(&keychainfake.Security{Refuses: keychainfake.Locked}),
		"you did not allow it": onMac(&keychainfake.Security{Refuses: keychainfake.Cancelled}),
		"Cannot autolaunch":    onLinux(&keychainfake.SecretTool{Broken: "secret-tool: Cannot autolaunch D-Bus\n"}),
		"signal 9":             onLinux(answers(func([]string) process.Result { return process.Result{ExitCode: -9} })),
	}
	for why, store := range broken {
		_, _, loadErr := store.Load("snow-dev")
		_, deleteErr := store.Delete("snow-dev")
		for _, err := range []error{loadErr, deleteErr, store.Save("snow-dev", "s3cret")} {
			has(t, err, errs.Auth, why, store.Title())
			said := err.Error() + errs.HintOf(err)
			if strings.Contains(said, "s3cret") || strings.Contains(said, hex.EncodeToString([]byte("s3cret"))) {
				t.Errorf("the secret is in the error: %s", said)
			}
			if why != "signal 9" && !strings.Contains(said, "environment variable") {
				t.Errorf("no way round it: %s", said)
			}
		}
	}
}

func TestTheEntryMacCouldNotTellApartIsNeverInTheError(t *testing.T) {
	store := onMac(answers(func(args []string) process.Result {
		if args[len(args)-1] == "-w" {
			return process.Result{Stdout: "abcd1234\n"}
		}
		return process.Result{ExitCode: 1, Stderr: "password: \"abcd1234\"\n"}
	}))
	_, _, err := store.Load("snow-dev")
	has(t, err, errs.Auth, "cannot read the macOS keychain: exit code 1")
	if strings.Contains(err.Error()+errs.HintOf(err), "abcd1234") {
		t.Errorf("the secret is in the error: %v", err)
	}
}

func TestLinuxWithoutSecretToolSaysWhatToInstall(t *testing.T) {
	store := Open(Options{GOOS: "linux", LookPath: func(string) (string, error) { return "", exec.ErrNotFound }})
	_, _, err := store.Load("snow-dev")
	has(t, err, errs.Auth, "cannot read the system keyring", "libsecret-tools", "environment variable")
}

func TestTheReasonAKeyringGivesIsShownWithoutItsLibrariesOwnNoise(t *testing.T) {
	noise := "(secret-tool:418): GLib-GObject-CRITICAL **: g_object_unref: assertion failed"
	_, _, err := onLinux(&keychainfake.SecretTool{Broken: noise + "\nsecret-tool: No D-Bus\n"}).Load("snow-dev")
	if err == nil || err.Error() != "cannot read the system keyring: No D-Bus" {
		t.Errorf("%v", err)
	}
}

// stopped is a command the person stopped with Ctrl-C.
type stopped struct{ cancel context.CancelFunc }

func (s stopped) Run(ctx context.Context, _ process.Request) (process.Result, error) {
	s.cancel()
	return process.Result{}, ctx.Err()
}

func TestAWaitThePersonStopsIsNoFailureOfTheKeychain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := Open(Options{GOOS: "darwin", Context: ctx, Runner: stopped{cancel}})
	if _, _, err := store.Load("snow-dev"); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

func TestOpenIsThisSystemsStore(t *testing.T) {
	want := map[string]string{"windows": "Windows Credential Manager", "darwin": "the macOS keychain", "linux": "the system keyring"}
	for goos, title := range want {
		if got := Open(Options{GOOS: goos}).Title(); got != title {
			t.Errorf("%s: %s", goos, got)
		}
	}
	if title, known := want[runtime.GOOS]; known && Open(Options{}).Title() != title {
		t.Errorf("here: %s", Open(Options{}).Title())
	}
}

// A profile's secret -------------------------------------------------------------------

func TestTheEnvironmentWinsAndTheKeychainIsThenLeftAlone(t *testing.T) {
	logged := &strings.Builder{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))
	defer slog.SetDefault(before)
	kept := keychainfake.New(map[string]string{"snow-dev": "kept"})
	env := map[string]string{"PASSWORD": "given"}
	source := Source{Getenv: func(name string) string { return env[name] }, Open: func(options Options) Store {
		if options.Service != Service {
			t.Errorf("opened %q", options.Service)
		}
		return kept
	}}
	if got, err := source.Find("PASSWORD", "snow-dev", nil); got != "given" || err != nil || len(kept.Asked) > 0 {
		t.Errorf("%q %v %v", got, err, kept.Asked)
	}
	said := logged.String()
	if !strings.Contains(said, "an environment variable is used, not the keychain") {
		t.Errorf("logged %s", said)
	}
	for _, never := range []string{"given", "snow-dev", "PASSWORD"} {
		if strings.Contains(said, never) {
			t.Errorf("logged %s", said)
		}
	}
	env["PASSWORD"] = ""
	if got, err := source.Find("PASSWORD", "snow-dev", nil); got != "kept" || err != nil {
		t.Errorf("%q %v", got, err)
	}
}

func TestACommandGivesTheSecretUnlessTheVariableHasIt(t *testing.T) {
	words, ran := commandfake.Touching(t)
	command := &secretcommand.Command{Setting: "password_command", Words: words, Config: commandfake.OwnConfig(t, "")}
	env := map[string]string{"PASSWORD": "given"}
	source := Source{Getenv: func(name string) string { return env[name] }, Open: func(Options) Store {
		t.Error("the keychain was opened")
		return keychainfake.New(nil)
	}}
	if got, err := source.Find("PASSWORD", "", command); got != "given" || err != nil {
		t.Errorf("%q %v", got, err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command was run")
	}
	env["PASSWORD"] = ""
	if got, err := source.Find("PASSWORD", "", command); got != "touched" || err != nil {
		t.Errorf("%q %v", got, err)
	}
}

func TestAProfileThatNamesNoSecretNeverOpensTheKeychain(t *testing.T) {
	source := Source{Getenv: func(string) string { return "" }, Open: func(Options) Store {
		t.Error("the keychain was opened")
		return keychainfake.New(nil)
	}}
	if got, err := source.Find("PASSWORD", "", nil); got != "" || err != nil {
		t.Errorf("%q %v", got, err)
	}
}

func TestASecretThatWasNeverSavedSaysHowToSaveIt(t *testing.T) {
	source := Source{Getenv: func(string) string { return "" }, Open: func(Options) Store { return keychainfake.New(nil) }}
	_, err := source.Find("PASSWORD", "snow-dev", nil)
	has(t, err, errs.Auth, `no secret is saved as "snow-dev"`, "secret set snow-dev", "PASSWORD")
	t.Setenv("LDO_TEST_PASSWORD", "from the real environment")
	if got, err := (Source{}).Find("LDO_TEST_PASSWORD", "", nil); got != "from the real environment" || err != nil {
		t.Errorf("%q %v", got, err)
	}
}

// The real one: always on Windows and macOS, and on Linux where a keyring is running
// (LDO_TEST_KEYRING=1), which a build machine or WSL has none of unless it starts one.

// entry is the real store, and a name of this test's own in it, gone when the test ends.
func entry(t *testing.T) (Store, string) {
	t.Helper()
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" && os.Getenv("LDO_TEST_KEYRING") != "1" {
		t.Skip("no keyring is running here")
	}
	store := Open(Options{})
	name := "test-" + strconv.FormatUint(rand.Uint64(), 36) + strconv.FormatUint(rand.Uint64(), 36)
	if _, found, err := store.Load(name); found || err != nil {
		t.Fatalf("%v %v", found, err)
	}
	t.Cleanup(func() {
		if _, err := store.Delete(name); err != nil {
			t.Error(err)
		}
		if removed, err := store.Delete(name); removed || err != nil {
			t.Errorf("still there: %v", err)
		}
	})
	return store, name
}

func TestThisSystemsOwnStoreGivesBackEverySharedCase(t *testing.T) {
	kept, name := entry(t)
	for _, item := range shared(t, "save") {
		mustSave(t, kept, name, sharedcases.Text(item, "value"))
		loads(t, kept, name, sharedcases.Text(item, "value"))
	}
}

func TestThisSystemsOwnStoreKeepsTheLongestItSaysItDoes(t *testing.T) {
	kept, name := entry(t)
	inner := kept.(*store)
	for _, item := range shared(t, "length") {
		repeat := sharedcases.Text(item, "repeat")
		size := len(repeat)
		if inner.utf16 {
			size = len(toUTF16(repeat))
		}
		longest := strings.Repeat(repeat, inner.limit/size)
		mustSave(t, kept, name, longest)
		loads(t, kept, name, longest)
		has(t, kept.Save(name, longest+repeat), errs.Input, "too long")
	}
}

func TestThisSystemsOwnStoreGivesBackAnyText(t *testing.T) {
	kept, name := entry(t)
	chosen := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	for range 12 {
		secret := anyText(chosen)
		mustSave(t, kept, name, secret)
		loads(t, kept, name, secret)
	}
}

func TestThisSystemsOwnStoreTakesChangesFromSeveralAtOnce(t *testing.T) {
	kept, name := entry(t)
	const count, workers = 12, 6
	jobs, removed := make(chan int), make([]bool, count)
	var team sync.WaitGroup
	for range workers {
		team.Go(func() {
			for at := range jobs { // every other one is removed again
				one := name + "-" + strconv.Itoa(at)
				if err := kept.Save(one, "value "+strconv.Itoa(at)); err != nil {
					t.Error(err)
				}
				if at%2 == 1 {
					gone, err := kept.Delete(one)
					removed[at] = gone && err == nil
				}
			}
		})
	}
	for at := range count {
		jobs <- at
	}
	close(jobs)
	team.Wait()
	for at := range count {
		one := name + "-" + strconv.Itoa(at)
		got, found, err := kept.Load(one)
		if err != nil || found == (at%2 == 1) || found && got != "value "+strconv.Itoa(at) || removed[at] != (at%2 == 1) {
			t.Errorf("%d: %q %v %v, removed %v", at, got, found, err, removed[at])
		}
		if _, err := kept.Delete(one); err != nil {
			t.Error(err)
		}
	}
}

func TestWindowsFindsWhatCmdkeyAdds(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Credential Manager is Windows only")
	}
	kept, name := entry(t)
	if said, err := exec.Command("cmdkey", "/generic:"+Service+":"+name, "/user:me", "/pass:by-hand").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	loads(t, kept, name, "by-hand")
}

func TestMacFindsWhatSecurityAdds(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the macOS keychain is macOS only")
	}
	for _, secret := range []string{"by-hand", "pässwörd", "70c3a47373", `back\slash`} {
		t.Run(secret, func(t *testing.T) {
			kept, name := entry(t)
			if said, err := exec.Command("/usr/bin/security", "add-generic-password", "-s", Service, "-a", name, "-w", secret).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, said)
			}
			loads(t, kept, name, secret)
			mustSave(t, kept, name, "another")
			loads(t, kept, name, "another")
		})
	}
}
