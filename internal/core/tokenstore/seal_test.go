package tokenstore

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/keychainfake"
)

const signIn = `{"RefreshToken":{"x":{"secret":"0.AX4A-refresh-token-of-ana"}}}`

// sealed is an encrypted store in a folder of the test's own, its key in keys.
func sealed(t *testing.T, keys keychain.Store) *File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state", "sign-ins.json")
	return &File{Path: path + ".sealed", Plain: path, Sealer: keySealer{keys}}
}

// again is the store as the next command opens it.
func again(store *File) *File {
	return &File{Path: store.Path, Plain: store.Plain, Sealer: store.Sealer, LockTimeout: store.LockTimeout}
}

func keeps(t *testing.T, store *File, key, want string) {
	t.Helper()
	if got, found, err := again(store).Load(key); got != want || found != (want != "") || err != nil {
		t.Errorf("%s: loaded %q %v %v, want %q", key, got, found, err, want)
	}
}

func save(t *testing.T, store Store, key, value string) {
	t.Helper()
	if err := store.Save(key, value); err != nil {
		t.Fatal(err)
	}
}

func contentOf(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// logged is what is logged from now to the end of the test.
func logged(t *testing.T) *strings.Builder {
	t.Helper()
	said := &strings.Builder{}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(said, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	return said
}

func TestAnEncryptedSignInIsReadBackAndIsNowhereInTheFile(t *testing.T) {
	keys := keychainfake.New(nil)
	store, said := sealed(t, keys), logged(t)
	save(t, store, "msal:app", signIn)
	save(t, store, "servicenow|dev", `{"refresh_token":"another"}`)
	keeps(t, store, "msal:app", signIn)
	keeps(t, store, "servicenow|dev", `{"refresh_token":"another"}`)
	text := contentOf(t, store.Path)
	key := keys.Saved["key"]
	for _, secret := range []string{"refresh", "0.AX4A", "msal", "servicenow", "another", key} {
		for _, form := range []string{secret, hex.EncodeToString([]byte(secret)), base64.RawStdEncoding.EncodeToString([]byte(secret))} {
			if bytes.Contains(text, []byte(form)) || strings.Contains(said.String(), form) {
				t.Errorf("%q can be read in the file or the log", form)
			}
		}
	}
	if !bytes.HasPrefix(text, []byte("ldo-go sign-ins, encrypted: 1\n")) {
		t.Errorf("starts %q", text[:32])
	}
	info, err := os.Stat(store.Path)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("%v %v", info.Mode(), err)
	}
	if raw, err := base64.StdEncoding.DecodeString(key); err != nil || len(raw) != 32 || len(keys.Saved) != 1 {
		t.Errorf("the keychain holds %v", keys.Saved)
	}
}

func TestEveryWriteIsEncryptedAnew(t *testing.T) {
	store := sealed(t, keychainfake.New(nil))
	seen := map[string]bool{}
	for range 50 {
		save(t, store, "k", signIn)
		nonce := string(contentOf(t, store.Path)[len(sealedHeader):][:12])
		if seen[nonce] {
			t.Fatal("a nonce was used twice")
		}
		seen[nonce] = true
	}
}

// What is written is AES-256-GCM as anyone's is: a nonce, the text and its tag, with the
// header authenticated too. A later version must still read a file like this one.
func TestTheLayoutIsTheOneLaterVersionsRead(t *testing.T) {
	key, nonce := bytes.Repeat([]byte{7}, 32), []byte("twelve bytes")
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	keys := keychainfake.New(map[string]string{"key": "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="})
	store := sealed(t, keys)
	header := []byte("ldo-go sign-ins, encrypted: 1\n")
	text := gcm.Seal(slices.Concat(header, nonce), nonce, []byte(`{"msal:app":"kept"}`), header)
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, text, 0o600); err != nil {
		t.Fatal(err)
	}
	keeps(t, store, "msal:app", "kept")
	save(t, store, "msal:app", "changed")
	written := contentOf(t, store.Path)[len(header):]
	opened, err := gcm.Open(nil, written[:12], written[12:], header)
	var data map[string]string
	if err != nil || json.Unmarshal(opened, &data) != nil || data["msal:app"] != "changed" {
		t.Errorf("%s %v", opened, err)
	}
}

// each sealer: the key in a keychain everywhere, and the system's own on Windows.
func sealers() map[string]Sealer {
	found := map[string]Sealer{"key": keySealer{keychainfake.New(nil)}}
	if runtime.GOOS == "windows" {
		found["account"] = systemSealer(nil)
	}
	return found
}

func TestWhatWasChangedOrCutShortIsNeverOpened(t *testing.T) {
	header, data := []byte("header"), []byte(`{"k":"0123456789"}`)
	for name, sealer := range sealers() {
		whole, err := sealer.Seal(data, header)
		if err != nil {
			t.Fatal(err)
		}
		if opened, ok, err := sealer.Open(whole, header); !ok || err != nil || !bytes.Equal(opened, data) {
			t.Fatalf("%s: %q %v %v", name, opened, ok, err)
		}
		shut := func(what string, sealed, header []byte) {
			t.Helper()
			// Windows' own format has a few bytes that change nothing: then it is all as it was.
			if opened, ok, err := sealer.Open(sealed, header); (ok && !bytes.Equal(opened, data)) || (ok && name == "key") || err != nil {
				t.Errorf("%s: %s: opened %q %v %v", name, what, opened, ok, err)
			}
		}
		for at := range whole {
			for _, bits := range []byte{1, 0x80, 0xFF} {
				changed := bytes.Clone(whole)
				changed[at] ^= bits
				shut("byte "+strconv.Itoa(at)+" changed", changed, header)
			}
			shut("cut at "+strconv.Itoa(at), whole[:at], header)
		}
		shut("with more after it", append(bytes.Clone(whole), 0), header)
		for _, other := range []string{"", "Header", "header2"} {
			if _, ok, err := sealer.Open(whole, []byte(other)); ok || err != nil {
				t.Errorf("%s: opened under the header %q: %v", name, other, err)
			}
		}
	}
}

func TestADamagedFileIsReplacedAndOnlyThen(t *testing.T) {
	for name, damage := range map[string]func([]byte) []byte{
		"changed": func(text []byte) []byte { text[len(text)-1] ^= 1; return text },
		"cut":     func(text []byte) []byte { return text[:len(text)-7] },
		"no more": func(text []byte) []byte { return text[:len(sealedHeader)] },
	} {
		store, said := sealed(t, keychainfake.New(nil)), logged(t)
		save(t, store, "msal:app", signIn)
		if err := os.WriteFile(store.Path, damage(contentOf(t, store.Path)), 0o600); err != nil {
			t.Fatal(err)
		}
		next := again(store)
		if value, found, err := next.Load("msal:app"); value != "" || found || err != nil {
			t.Errorf("%s: %q %v %v", name, value, found, err)
		}
		if count := strings.Count(said.String(), "cannot be decrypted, so is not used"); count != 1 {
			t.Errorf("%s: said %d times: %s", name, count, said)
		}
		save(t, next, "msal:app", "new")
		keeps(t, store, "msal:app", "new")
	}
}

func TestAFileOfAnotherLayoutIsLeftAlone(t *testing.T) {
	for _, text := range []string{"ldo-go sign-ins, encrypted: 2\nabcdefghijklmnopqrstuvwxyz0123456789", `{"msal:app":"plain"}`, "x"} {
		store := sealed(t, keychainfake.New(nil))
		if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(store.Path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, loadErr := store.Load("k")
		_, deleteErr := store.Delete("k")
		for _, err := range []error{loadErr, deleteErr, store.Save("k", "v")} {
			if !errs.Is(err, errs.Auth) || !strings.Contains(err.Error(), "is not a sign-in file this version wrote") {
				t.Errorf("%v", err)
			}
		}
		if string(contentOf(t, store.Path)) != text {
			t.Error("it was changed")
		}
	}
}

func TestAnotherOrNoKeyMeansSigningInAgain(t *testing.T) {
	other := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	for name, change := range map[string]func(map[string]string){
		"gone":      func(saved map[string]string) { delete(saved, "key") },
		"another":   func(saved map[string]string) { saved["key"] = other },
		"no key":    func(saved map[string]string) { saved["key"] = "not base64" },
		"too short": func(saved map[string]string) { saved["key"] = "AAAA" },
	} {
		keys := keychainfake.New(nil)
		store := sealed(t, keys)
		save(t, store, "msal:app", signIn)
		change(keys.Saved)
		keeps(t, store, "msal:app", "")
		save(t, store, "msal:app", "new")
		keeps(t, store, "msal:app", "new")
		if (keys.Saved["key"] == other) != (name == "another") {
			t.Errorf("%s: the key is now %q", name, keys.Saved["key"])
		}
	}
}

func TestAKeychainOutOfReachLosesNothing(t *testing.T) {
	keys := keychainfake.New(nil)
	store := sealed(t, keys)
	save(t, store, "msal:app", signIn)
	text, key := contentOf(t, store.Path), keys.Saved["key"]
	keys.Err = errs.Authf("cannot read the macOS keychain: it is locked").WithHint("unlock it")
	next := again(store)
	_, _, loadErr := next.Load("msal:app")
	_, deleteErr := next.Delete("msal:app")
	for _, err := range []error{loadErr, deleteErr, next.Save("msal:app", "new")} {
		if !errs.Is(err, errs.Auth) || err.Error() != "the sign-in cannot be kept encrypted: cannot read the macOS keychain: it is locked" ||
			errs.HintOf(err) != "unlock it" {
			t.Errorf("%v (%s)", err, errs.HintOf(err))
		}
	}
	keys.Err = nil
	if !bytes.Equal(contentOf(t, store.Path), text) || keys.Saved["key"] != key {
		t.Error("the file or its key was changed")
	}
	keeps(t, store, "msal:app", signIn)
}

func TestNobodyIsAskedToSignInWhenItCouldNotBeKept(t *testing.T) {
	keys := keychainfake.New(nil)
	keys.Err = errs.Authf("cannot read the system keyring")
	store := sealed(t, keys)
	if _, _, err := store.Load("msal:app"); !errs.Is(err, errs.Auth) {
		t.Errorf("the first look at an empty store said nothing: %v", err)
	}
	if _, err := os.Stat(store.Path); err == nil {
		t.Error("a file was written")
	}
}

func TestTheHintOfThisSystemsOwnSaysWhatToDoInstead(t *testing.T) {
	var asked keychain.Options
	store := newKeySealer(func(options keychain.Options) keychain.Store {
		asked = options
		return keychain.Open(keychain.Options{Service: options.Service, Instead: options.Instead, GOOS: "linux",
			LookPath: func(string) (string, error) { return "", os.ErrNotExist }})
	})
	_, err := store.Seal([]byte("{}"), nil)
	if hint := errs.HintOf(err); !strings.Contains(hint, "libsecret-tools") || !strings.HasSuffix(hint, instead) {
		t.Errorf("%v: %s", err, hint)
	}
	if asked.Service != "ldo-go-sign-in" {
		t.Errorf("the key is kept under %q", asked.Service)
	}
}

// What was kept in the plain file before -------------------------------------------------

func TestAnEarlierSignInIsMovedOutOfThePlainFileOnce(t *testing.T) {
	store, said := sealed(t, keychainfake.New(nil)), logged(t)
	plain := &File{Path: store.Plain}
	save(t, plain, "msal:app", signIn)
	save(t, plain, "msal:other", "another")
	keeps(t, store, "msal:app", signIn)
	if _, found, _ := plain.Load("msal:app"); found || bytes.Contains(contentOf(t, plain.Path), []byte("0.AX4A")) {
		t.Error("the plain file still has it")
	}
	if !strings.Contains(said.String(), "moved a sign-in") {
		t.Errorf("logged %s", said)
	}
	keeps(t, store, "msal:app", signIn)
	// The next profile's is still there, and is moved when it is asked for.
	keeps(t, store, "msal:other", "another")
	if _, found, _ := plain.Load("msal:other"); found {
		t.Error("the plain file still has the other")
	}
}

func TestASignOutIsNotUndoneByThePlainFile(t *testing.T) {
	store := sealed(t, keychainfake.New(nil))
	plain := &File{Path: store.Plain}
	save(t, plain, "msal:app", signIn)
	// Signed out before it was ever moved: it is forgotten in both.
	if gone, err := store.Delete("msal:app"); !gone || err != nil {
		t.Errorf("%v %v", gone, err)
	}
	if _, found, _ := plain.Load("msal:app"); found {
		t.Error("the plain file still has it")
	}
	// A profile that keeps its own in the plain file, for the same app, is another's.
	save(t, plain, "msal:app", "of a file profile")
	keeps(t, store, "msal:app", "")
	if gone, err := again(store).Delete("msal:app"); gone || err != nil {
		t.Errorf("%v %v", gone, err)
	}
	if value, _, _ := plain.Load("msal:app"); value != "of a file profile" {
		t.Errorf("the other profile lost its sign-in: %q", value)
	}
}

func TestAPlainFileThatCannotBeUsedIsSaidAndLeft(t *testing.T) {
	store, said := sealed(t, keychainfake.New(nil)), logged(t)
	if err := os.MkdirAll(filepath.Dir(store.Plain), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Plain, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	keeps(t, store, "msal:app", "")
	if !strings.Contains(said.String(), "not looking for an earlier sign-in") || string(contentOf(t, store.Plain)) != "not json" {
		t.Errorf("logged %s", said)
	}
}

func TestAPlainCopyThatCannotBeRemovedIsSaid(t *testing.T) {
	store, said := sealed(t, keychainfake.New(nil)), logged(t)
	plain := &File{Path: store.Plain}
	save(t, plain, "msal:app", signIn)
	letGo, err := plain.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer letGo()
	store.LockTimeout = 60 * time.Millisecond
	keeps(t, store, "msal:app", signIn)
	if !strings.Contains(said.String(), "still has it as it was, and is yours to delete") {
		t.Errorf("logged %s", said)
	}
}

func TestAnEncryptedSignInIsNotTakenWhenThePersonHasNone(t *testing.T) {
	store := sealed(t, keychainfake.New(nil))
	keeps(t, store, "msal:app", "")
	if gone, err := store.Delete("msal:app"); gone || err != nil {
		t.Errorf("%v %v", gone, err)
	}
	save(t, store, "msal:app", signIn)
	if gone, err := store.Delete("msal:app"); !gone || err != nil {
		t.Errorf("%v %v", gone, err)
	}
	keeps(t, store, "msal:app", "")
}

// oneKey is a keychain that counts the keys saved in it.
type oneKey struct {
	*keychainfake.Store
	mu    sync.Mutex
	saves int
}

func (o *oneKey) Save(name, value string) error {
	o.mu.Lock()
	o.saves++
	o.mu.Unlock()
	time.Sleep(20 * time.Millisecond) // as long as a real one takes, so the others get in
	return o.Store.Save(name, value)
}

func TestCommandsAtOnceShareOneKeyAndKeepEverySignIn(t *testing.T) {
	keys := &oneKey{Store: keychainfake.New(nil)}
	store := sealed(t, keys)
	var group sync.WaitGroup
	for index := range 12 {
		group.Go(func() {
			key := "msal:" + strconv.Itoa(index)
			mine := again(store)
			if _, found, err := mine.Load(key); found || err != nil {
				t.Errorf("%v %v", found, err)
			}
			if err := mine.Save(key, signIn+key); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	for index := range 12 {
		key := "msal:" + strconv.Itoa(index)
		keeps(t, store, key, signIn+key)
	}
	if keys.saves != 1 {
		t.Errorf("%d keys were made", keys.saves)
	}
}

// The real one: always on Windows and macOS, and on Linux where a keyring is running.

func TestThisSystemsOwnKeepsASignInEncrypted(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" && os.Getenv("LDO_TEST_KEYRING") != "1" {
		t.Skip("no keyring is running here")
	}
	service := "ldo-go-test-" + strconv.FormatUint(rand.Uint64(), 36)
	open := func(options keychain.Options) keychain.Store {
		options.Service = service // so the key of the person's own sign-ins is left alone
		return keychain.Open(options)
	}
	keys := keychain.Open(keychain.Options{Service: service})
	t.Cleanup(func() {
		if _, err := keys.Delete(keyName); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(t.TempDir(), "sign-ins.json")
	store := &File{Path: path + ".sealed", Plain: path, Sealer: systemSealer(open)}
	keeps(t, store, "msal:app", "")
	long := signIn + strings.Repeat("пароль 😀 0123456789", 4000) // longer than any keychain holds
	save(t, store, "msal:app", long)
	keeps(t, store, "msal:app", long)
	if bytes.Contains(contentOf(t, store.Path), []byte("refresh")) {
		t.Error("the sign-in can be read in the file")
	}
	if gone, err := store.Delete("msal:app"); !gone || err != nil {
		t.Errorf("%v %v", gone, err)
	}
	keeps(t, store, "msal:app", "")
	_, found, err := keys.Load(keyName)
	if want := runtime.GOOS != "windows"; found != want || err != nil {
		t.Errorf("a key in the keychain: %v %v, want %v", found, err, want)
	}
}
