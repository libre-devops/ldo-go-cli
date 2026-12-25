// Package tokenstore keeps a sign-in between commands: a profile's token_cache.
//
//   - memory: nowhere. The sign-in lasts one command and is gone after.
//   - keychain: a file that only your account on this machine can decrypt. A copy of it is of
//     no use without the key, which the operating system keeps (see Sealer): a sign-in is too
//     long to be kept in a keychain itself. A program running as you can still ask for the key.
//   - file (the default): a JSON file that only your account may read (mode 0600), as the
//     Azure CLI keeps its own tokens on Linux. Anyone who can act as you, or as root, or
//     who gets a copy of the file can use what is in it.
//
// A refresh token is as good as a sign-in until it expires or is revoked, so a file that
// other accounts can read is refused rather than used, as ssh refuses a readable key.
// Two commands can run at once: the file is changed under a lock, with a temporary file of
// its own renamed into place, so neither loses the other's sign-in.
package tokenstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
)

// Caches are where a sign-in can be kept between commands: a profile's token_cache.
var Caches = []string{"file", "keychain", "memory"}

// DefaultCache is where a sign-in is kept unless a profile says otherwise.
const DefaultCache = "file"

// FileEnv names another file to keep sign-ins in.
var FileEnv = brand.EnvVar("TOKEN_CACHE")

// Store is named secrets that outlast one command (or, for Memory, do not).
type Store interface {
	// Load is the value kept under key, and whether there is one.
	Load(key string) (string, bool, error)
	// Save keeps value under key, replacing what was there.
	Save(key, value string) error
	// Delete forgets key: true when there was something to forget.
	Delete(key string) (bool, error)
}

// Memory keeps values for this run alone.
type Memory struct {
	mu     sync.Mutex
	values map[string]string
}

// NewMemory is an empty memory store.
func NewMemory() *Memory { return &Memory{values: map[string]string{}} }

// Load is the value kept under key.
func (m *Memory) Load(key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	return value, ok, nil
}

// Save keeps value under key.
func (m *Memory) Save(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[key] = value
	return nil
}

// Delete forgets key.
func (m *Memory) Delete(key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.values[key]
	delete(m.values, key)
	return ok, nil
}

// File keeps values in one JSON file only its owner can read, encrypted when it has a Sealer.
type File struct {
	Path string
	// Sealer encrypts what the file holds; it is plain JSON when nil.
	Sealer Sealer
	// Plain is the file of plain JSON that ldo-go kept these sign-ins in before it could
	// encrypt them. Each is moved out of it the first time it is asked for here.
	Plain string
	// LockTimeout is how long to wait for another command's lock; 10s when zero.
	LockTimeout time.Duration
	// told is that the person was told, once, that what the file holds cannot be decrypted.
	told sync.Once
}

// DefaultPath is where sign-ins are kept unless LDO_TOKEN_CACHE names a file: the
// platform's state folder (~/.local/state/ldo on Linux, %LOCALAPPDATA%\ldo on Windows),
// in a file of this tool's own beside the Python ldo's.
func DefaultPath() string {
	if override := os.Getenv(FileEnv); override != "" {
		return override
	}
	var base string
	switch runtime.GOOS {
	case "windows":
		base = os.Getenv("LOCALAPPDATA")
	case "darwin":
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "Library", "Application Support")
	default:
		base = os.Getenv("XDG_STATE_HOME")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, ".local", "state")
		}
	}
	return filepath.Join(base, brand.ConfigDir, brand.Command+"-sign-ins.json")
}

// Open is the store a profile's token_cache names. open opens the operating system's
// keychain, which has the key of an encrypted one; its own when nil.
func Open(cache string, open keychain.Opener) (Store, error) {
	switch cache {
	case "memory":
		return NewMemory(), nil
	case "", "file":
		return &File{Path: DefaultPath()}, nil
	case "keychain":
		return &File{Path: DefaultPath() + ".sealed", Sealer: systemSealer(open), Plain: DefaultPath()}, nil
	}
	return nil, errs.Configf("unknown token_cache %q", cache).WithHint("use file, keychain or memory")
}

// Load is the value kept under key.
func (f *File) Load(key string) (string, bool, error) {
	data, err := f.read()
	if err != nil {
		return "", false, err
	}
	value, found := data[key]
	if f.Sealer == nil {
		return value, found, nil
	}
	if !found {
		if value, err = f.adopt(key); err != nil {
			return "", false, err
		}
	}
	return value, value != "", nil
}

// adopt is the first use of key in an encrypted file: the value the plain file has for it,
// moved here, or "". Either way the file then has the key, so the plain one is never asked
// about it again: what another profile keeps there later is not this one's. It also shows
// that a sign-in can be kept here, before anyone is asked to make one.
func (f *File) adopt(key string) (string, error) {
	plain := &File{Path: f.Plain, LockTimeout: f.LockTimeout}
	value, moved := "", false
	err := f.changing(func(data map[string]string) bool {
		if kept, found := data[key]; found { // another command was first
			value = kept
			return false
		}
		kept, found, err := plain.Load(key)
		if err != nil {
			slog.Warn("not looking for an earlier sign-in: " + err.Error())
		}
		value, moved = kept, found
		data[key] = kept
		return true
	})
	if err != nil || !moved {
		return value, err
	}
	slog.Info("moved a sign-in from " + f.Plain + " to " + f.Path + ", which is encrypted")
	if _, err := plain.Delete(key); err != nil {
		slog.Warn("the sign-in is now encrypted, but " + f.Plain + " still has it as it was, and is yours to delete: " + err.Error())
	}
	return value, nil
}

// Save keeps value under key, under the lock.
func (f *File) Save(key, value string) error {
	return f.changing(func(data map[string]string) bool {
		data[key] = value
		return true
	})
}

// Delete forgets key, under the lock.
func (f *File) Delete(key string) (bool, error) {
	if f.Sealer != nil {
		// Load moves a sign-in that is still in the plain file, so that one goes too. The key
		// stays, with nothing under it: see adopt.
		if _, found, err := f.Load(key); err != nil || !found {
			return false, err
		}
		return true, f.Save(key, "")
	}
	found := false
	err := f.changing(func(data map[string]string) bool {
		_, found = data[key]
		delete(data, key)
		return found
	})
	return found, err
}

func (f *File) changing(change func(map[string]string) bool) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return errs.Authf("cannot make the folder for %s: %v", f.Path, err)
	}
	unlock, err := f.lock()
	if err != nil {
		return err
	}
	defer unlock()
	data, err := f.read()
	if err != nil {
		return err
	}
	if !change(data) {
		return nil
	}
	return f.write(data)
}

func (f *File) read() (map[string]string, error) {
	data := map[string]string{}
	info, err := os.Stat(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return data, nil
	}
	if err != nil {
		return nil, errs.Authf("cannot read %s: %v", f.Path, err)
	}
	if exposed(info) {
		return nil, errs.Authf("%s can be read by other accounts, so its sign-ins are not used", f.Path).
			WithHint("make it yours alone: chmod 600 %s", f.Path)
	}
	text, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, errs.Authf("cannot read %s: %v", f.Path, err)
	}
	notOurs := errs.Authf("%s is not a sign-in file this version wrote", f.Path).WithHint("delete it, and sign in again")
	if f.Sealer != nil && len(text) > 0 {
		sealed, ours := bytes.CutPrefix(text, sealedHeader)
		if !ours {
			return nil, notOurs
		}
		opened, ok, err := f.Sealer.Open(sealed, sealedHeader)
		if err != nil {
			return nil, err
		}
		if !ok {
			f.told.Do(func() {
				slog.Warn(f.Path + " cannot be decrypted, so is not used: it was damaged, or its key is gone. Sign in again")
			})
			return data, nil
		}
		text = opened
		defer clear(opened)
	}
	if len(text) > 0 && (json.Unmarshal(text, &data) != nil || data == nil) {
		return nil, notOurs
	}
	return data, nil
}

func exposed(info fs.FileInfo) bool {
	// Windows has no such modes; its profile folder is the owner's alone.
	return runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0
}

func (f *File) write(data map[string]string) error {
	text, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	if f.Sealer != nil {
		sealed, err := f.Sealer.Seal(text, sealedHeader)
		clear(text)
		if err != nil {
			return err
		}
		text = slices.Concat(sealedHeader, sealed)
	}
	temporary, err := os.CreateTemp(filepath.Dir(f.Path), "."+filepath.Base(f.Path)+".*.tmp")
	if err != nil {
		return errs.Authf("cannot write %s: %v", f.Path, err)
	}
	name := temporary.Name()
	defer os.Remove(name) // gone once renamed; removed if anything failed first
	if err := temporary.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		temporary.Close()
		return errs.Authf("cannot write %s: %v", f.Path, err)
	}
	_, err = temporary.Write(text)
	if err == nil {
		err = temporary.Sync() // on the disk before it is renamed, so a power cut leaves no empty file
	}
	if err != nil {
		temporary.Close()
		return errs.Authf("cannot write %s: %v", f.Path, err)
	}
	if err := temporary.Close(); err != nil {
		return errs.Authf("cannot write %s: %v", f.Path, err)
	}
	if err := os.Rename(name, f.Path); err != nil {
		return errs.Authf("cannot write %s: %v", f.Path, err)
	}
	return nil
}

// lock takes the lock beside the store, waiting for another command to let it go. The system
// holds it, on an open file, and lets go of it when the command that has it ends, however it
// ends. The lock file is never removed: a command waiting on it would then hold one that the
// next command does not see.
func (f *File) lock() (func(), error) {
	path := filepath.Join(filepath.Dir(f.Path), "."+filepath.Base(f.Path)+".lock")
	timeout := f.LockTimeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errs.Authf("cannot lock %s: %v", f.Path, err)
	}
	for deadline := time.Now().Add(timeout); ; time.Sleep(50 * time.Millisecond) {
		held, err := tryLock(handle)
		if err == nil && held {
			return func() { _ = handle.Close() }, nil // which lets go of it: nothing is written to it
		}
		if err == nil && time.Now().Before(deadline) {
			continue
		}
		_ = handle.Close()
		if err != nil {
			return nil, errs.Authf("cannot lock %s: %v", f.Path, err)
		}
		return nil, errs.Authf("another command has held %s for %s", path, timeout).
			WithHint("it may be waiting for someone to sign in or to unlock the keychain: try again when it has finished")
	}
}
