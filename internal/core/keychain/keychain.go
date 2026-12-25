// Package keychain keeps secrets in the operating system's own store, for profiles to name.
//
// A password or an API token is saved once, under a name, and a profile in the config file
// says only the name (password_keychain = "snow-dev"). An environment variable still wins,
// so a pipeline needs no store. It is kept in:
//
//   - Windows: Credential Manager, as a generic credential called ldo:<name>;
//   - macOS: the login keychain, through security, which macOS comes with;
//   - Linux: the Secret Service (GNOME Keyring, KWallet, KeePassXC), through secret-tool.
//
// Each is found by the same service and name, and written the same way, by the Python ldo and
// LibreDevOpsHelpers, so a secret saved by one is there for the others. Only your own account
// can read it, but any program running as you can.
//
// A secret comes back exactly as it was given or not at all. Saving one reads it back, and is
// an error when it differs; one that a store would cut short is refused before it is sent. It
// never goes on a command line, where other accounts could see it, and no error repeats it.
package keychain

import (
	"bytes"
	"context"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// Service is what every secret is kept under: the config folder's name, which the tools
// that share the config file share.
var Service = brand.ConfigDir

// Naming is what a secret can be called.
const Naming = "lowercase letters, digits, '-' and '_', and at most 64 of them"

// namePattern is safe wherever it goes: a credential's name, a command's argument, a line
// security reads.
var namePattern = regexp.MustCompile(`\A[a-z0-9][a-z0-9_-]{0,63}\z`)

// IsName reports whether a secret can be saved under value.
func IsName(value string) bool { return namePattern.MatchString(value) }

// CheckName is an Input error when no secret can be saved under value.
func CheckName(value string) error {
	if !IsName(value) {
		return errs.Inputf("a secret's name is %s", Naming)
	}
	return nil
}

// Store is an operating system's store of secrets, each under a name.
type Store interface {
	// Title is what a sentence calls it.
	Title() string
	// Load is the secret saved as name, and whether there is one.
	Load(name string) (string, bool, error)
	// Save saves value as name, replacing what was there, and checks that it is there.
	Save(name, value string) error
	// Delete removes name: true when there was something to remove, and now there is not.
	Delete(name string) (bool, error)
}

// Options are how a store is opened. All are optional.
type Options struct {
	// Service is what the secrets are kept under, Service when empty.
	Service string
	// Instead is what to do without a keychain, for the hint of an error: to use the
	// environment variable when empty.
	Instead string
	// Context ends a command that is waited for, on Ctrl-C.
	Context context.Context
	// GOOS is the system whose store it is: this one when empty.
	GOOS string
	// Runner runs security or secret-tool, and LookPath finds secret-tool.
	Runner   process.Runner
	LookPath process.LookPath
	// Credentials are Windows Credential Manager.
	Credentials Credentials
}

// Open is an operating system's store. Nothing is read until a secret is asked for.
func Open(options Options) Store {
	if options.Service == "" {
		options.Service = Service
	}
	if options.Instead == "" {
		options.Instead = "use the environment variable"
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	if options.GOOS == "" {
		options.GOOS = runtime.GOOS
	}
	switch options.GOOS {
	case "windows":
		return newWindows(options)
	case "darwin":
		return newMac(options)
	}
	return newLinux(options)
}

// kept is how one system keeps bytes under a name.
type kept interface {
	// read is the bytes kept as name, and whether there are any.
	read(name string) ([]byte, bool, error)
	// write keeps data as name, replacing what was there.
	write(name string, data []byte) error
	// remove removes one entry called name: true when there was one.
	remove(name string) (bool, error)
	// turn is held while an entry is changed and checked, until what it gives is called:
	// nothing, for a store that takes changes from several commands at once.
	turn() (release func())
	// readBack is read, once a change to name can be seen.
	readBack(name string) ([]byte, bool, error)
}

// store is what every system's has in common: what goes in comes out, or it is an error.
type store struct {
	kept  kept
	title string
	// limit is the most bytes one secret can be.
	limit int
	// utf16 is that it keeps text as Windows does, in UTF-16.
	utf16 bool
	// again is how often a change is made again, while it is not there to see.
	again int
}

func (s *store) Title() string { return s.title }

func (s *store) Load(name string) (string, bool, error) {
	if err := CheckName(name); err != nil {
		return "", false, err
	}
	data, found, err := s.kept.read(name)
	if err != nil || !found || len(data) == 0 {
		return "", false, err
	}
	value, ok := s.text(data)
	if !ok {
		return "", false, errs.Authf("what %s keeps as %q is not text", s.title, name)
	}
	return value, true, nil
}

func (s *store) Save(name, value string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	data, err := s.bytes(value)
	if err != nil {
		return err
	}
	defer s.kept.turn()()
	for range 1 + s.again {
		if err := s.kept.write(name, data); err != nil {
			return err
		}
		if now, found, err := s.kept.readBack(name); err != nil || found && bytes.Equal(now, data) {
			return err
		}
	}
	return errs.Authf("%s did not keep the secret as it was given", s.title).
		WithHint("another entry may have the same name: %s, then save it again", brand.Suggest("secret delete "+name))
}

func (s *store) Delete(name string) (bool, error) {
	if err := CheckName(name); err != nil {
		return false, err
	}
	defer s.kept.turn()()
	for try := range 1 + s.again {
		if removed, err := s.kept.remove(name); err != nil || !removed {
			return try > 0 && err == nil, err
		}
		if _, still, err := s.kept.readBack(name); err != nil || !still {
			return err == nil, err
		}
	}
	return false, errs.Authf("%s still has a secret called %q", s.title, name).
		WithHint("there may be more than one: run the same again to remove the next")
}

// bytes is value as this store keeps it: an Input error for one it would not give back.
func (s *store) bytes(value string) ([]byte, error) {
	switch {
	case value == "":
		return nil, errs.Inputf("the secret is empty")
	case strings.Contains(value, "\x00"):
		return nil, errs.Inputf("the secret has a null character in it, which would end it there")
	case !utf8.ValidString(value):
		return nil, errs.Inputf("the secret is not text")
	}
	data := []byte(value)
	if s.utf16 {
		data = toUTF16(value)
	}
	if len(data) > s.limit {
		return nil, errs.Inputf("the secret is too long for %s", s.title).
			WithHint("it can be %d bytes, and this is %d", s.limit, len(data))
	}
	return data, nil
}

// text is what is kept as text, or false when it is not text.
func (s *store) text(data []byte) (string, bool) {
	if !s.utf16 {
		return string(data), utf8.Valid(data)
	}
	if len(data)%2 != 0 {
		return "", false
	}
	units := make([]uint16, 0, len(data)/2)
	for at := 0; at < len(data); at += 2 {
		units = append(units, uint16(data[at])|uint16(data[at+1])<<8)
	}
	value := string(utf16.Decode(units))
	// Decode makes U+FFFD of half a pair, so text that is not what was kept was not text.
	return value, string(toUTF16(value)) == string(data)
}

func toUTF16(value string) []byte {
	units := utf16.Encode([]rune(value))
	data := make([]byte, 0, 2*len(units))
	for _, unit := range units {
		data = append(data, byte(unit), byte(unit>>8))
	}
	return data
}
