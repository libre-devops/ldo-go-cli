// Package keychainfake is a keychain for tests, and fakes of what the real ones are reached
// through.
//
// The two commands act as their own source says they do, the parts that lose a secret
// included: https://github.com/apple-oss-distributions/Security (SecurityTool) and
// https://gitlab.gnome.org/GNOME/libsecret (tool/secret-tool.c). The tests of
// internal/core/keychain run against the real ones too, where there are any.
package keychainfake

import (
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// Store is a keychain for one test, holding Saved.
type Store struct {
	mu    sync.Mutex
	Saved map[string]string
	// Asked is every name that was loaded, in order.
	Asked []string
	// Err is what every call fails with, when it is set: a keychain out of reach.
	Err error
}

// New is a keychain holding saved.
func New(saved map[string]string) *Store {
	if saved == nil {
		saved = map[string]string{}
	}
	return &Store{Saved: saved}
}

// Title is what a sentence calls it.
func (s *Store) Title() string { return "the test keychain" }

// Load is the secret saved as name.
func (s *Store) Load(name string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Asked = append(s.Asked, name)
	value, found := s.Saved[name]
	if s.Err != nil {
		return "", false, s.Err
	}
	return value, found, nil
}

// Save saves value as name.
func (s *Store) Save(name, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err == nil {
		s.Saved[name] = value
	}
	return s.Err
}

// Delete removes name.
func (s *Store) Delete(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err != nil {
		return false, s.Err
	}
	_, found := s.Saved[name]
	delete(s.Saved, name)
	return found, nil
}

// Entry is one of CredentialManager's.
type Entry struct {
	User string
	Blob []byte
}

// CredentialManager is Windows' calls (keychain.Credentials), over a map.
type CredentialManager struct {
	Kept map[string]Entry
	// Broken is that every call fails, as it does for a service.
	Broken bool
	// Forgets is that what is written is not kept, and Undeletes that nothing goes.
	Forgets, Undeletes bool
	// MixesUp is how many of the next changes go wrong as they do in Windows: each is right when
	// it is read at once, and undone when it settles.
	MixesUp int
	// Calls are what was called, each with the lock that was held: "write" and its name.
	Calls  [][2]string
	held   string
	undone map[string]Entry
}

// Settle shows what is kept.
func (c *CredentialManager) Settle() {
	c.Calls = append(c.Calls, [2]string{"settle", c.held})
	if c.undone != nil {
		c.Kept, c.undone = c.undone, nil
	}
}

// change is that something is about to change.
func (c *CredentialManager) change() {
	if c.MixesUp > 0 {
		c.MixesUp--
		c.undone = map[string]Entry{}
		maps.Copy(c.undone, c.Kept)
	}
}

// Turn holds the lock called name.
func (c *CredentialManager) Turn(name string) func() {
	if c.held != "" {
		panic("a turn is taken while another is held")
	}
	c.held = name
	return func() { c.held = "" }
}

// windowsError is an error in Windows' own words, which are a sentence.
type windowsError string

func (e windowsError) Error() string { return string(e) }

func (c *CredentialManager) check(call string) error {
	c.Calls = append(c.Calls, [2]string{call, c.held})
	if c.Broken {
		return windowsError("A specified logon session does not exist. It may already have been terminated.")
	}
	return nil
}

func (c *CredentialManager) Read(target string) ([]byte, bool, error) {
	entry, found := c.Kept[target]
	return slices.Clone(entry.Blob), found, c.check("read")
}

func (c *CredentialManager) Write(target, user string, blob []byte) error {
	if err := c.check("write"); err != nil {
		return err
	}
	if len(blob) > 2560 {
		return windowsError("The stub received bad data.")
	}
	c.change()
	if !c.Forgets {
		if c.Kept == nil {
			c.Kept = map[string]Entry{}
		}
		c.Kept[target] = Entry{User: user, Blob: slices.Clone(blob)}
	}
	return nil
}

func (c *CredentialManager) Delete(target string) (bool, error) {
	_, found := c.Kept[target]
	c.change()
	if !c.Undeletes {
		delete(c.Kept, target)
	}
	return found, c.check("delete")
}

// Call is one run of a command: its arguments, and what it was given to read.
type Call struct {
	Args  []string
	Stdin []byte
}

// security's errors, of the keychain's own.
const (
	NotFound  = -25300
	Duplicate = -25299
	Locked    = -25308
	Cancelled = -128
)

// securityLine is what security reads of a line before it takes the rest for another command.
const securityLine = 4095

// Security is macOS's security.
type Security struct {
	Kept  map[string][]byte // by "service account"
	Calls []Call
	// Refuses is an error of the keychain's own to end with.
	Refuses int
}

// Run answers request as security does.
func (s *Security) Run(_ context.Context, request process.Request) (process.Result, error) {
	s.Calls = append(s.Calls, Call{Args: request.Args, Stdin: request.Stdin})
	if s.Kept == nil {
		s.Kept = map[string][]byte{}
	}
	if !slices.Equal(request.Args, []string{"-i"}) {
		return s.command(request.Args), nil
	}
	var done process.Result
	for line := range strings.Lines(string(request.Stdin)) {
		line = strings.TrimSuffix(line, "\n")
		for len(line) > 0 {
			part := line[:min(len(line), securityLine)]
			line = line[len(part):]
			if strings.ContainsAny(part, `"'\`) {
				return process.Result{}, fmt.Errorf("this fake does not read quotes")
			}
			ended := s.command(strings.Fields(part))
			done.ExitCode, done.Stderr = ended.ExitCode, done.Stderr+ended.Stderr
		}
	}
	return done, nil
}

func (s *Security) command(args []string) process.Result {
	given, flags := map[string]string{}, []string{}
	for at := 1; at < len(args); at++ {
		if slices.Contains([]string{"-s", "-a", "-X"}, args[at]) && at+1 < len(args) {
			given[args[at]] = args[at+1]
			at++
			continue
		}
		flags = append(flags, args[at])
	}
	entry := given["-s"] + " " + given["-a"]
	secret, found := s.Kept[entry]
	const missing = "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n"
	switch args[0] {
	case "add-generic-password":
		switch {
		case s.Refuses != 0:
			return refused(s.Refuses, "security: SecKeychainItemCreateFromContent: refused\n")
		case found && !slices.Contains(flags, "-U"):
			return refused(Duplicate, "security: The specified item already exists in the keychain.\n")
		}
		s.Kept[entry], _ = hex.DecodeString(given["-X"])
		return process.Result{}
	case "find-generic-password":
		switch {
		case s.Refuses != 0:
			return refused(s.Refuses, "") // it says nothing of why
		case !found:
			return refused(NotFound, missing)
		case slices.Contains(flags, "-w"):
			if printable(secret, "") {
				return process.Result{Stdout: string(secret) + "\n"}
			}
			return process.Result{Stdout: hex.EncodeToString(secret) + "\n"}
		}
		return process.Result{Stdout: "keychain: \"login.keychain-db\"\n", Stderr: "password: " + shown(secret) + "\n"}
	case "delete-generic-password":
		switch {
		case s.Refuses != 0:
			return refused(s.Refuses, "")
		case !found:
			return refused(NotFound, missing)
		}
		delete(s.Kept, entry)
		return process.Result{Stderr: "password has been deleted.\n"}
	}
	return process.Result{ExitCode: 1, Stderr: fmt.Sprintf("security: unknown command %q\n", args[0])}
}

// refused is a run that ends with an error of the keychain's: its last byte.
func refused(status int, stderr string) process.Result {
	return process.Result{ExitCode: status & 0xFF, Stderr: stderr}
}

func printable(secret []byte, but string) bool {
	for _, each := range secret {
		if each < 0x20 || each > 0x7E || strings.ContainsRune(but, rune(each)) {
			return false
		}
	}
	return true
}

// shown is a secret as security -g writes it: in hexadecimal first when it is not all plain.
func shown(secret []byte) string {
	if printable(secret, `\`) {
		return `"` + string(secret) + `"`
	}
	return fmt.Sprintf("0x%X  %q", secret, "...")
}

// secretToolBuffer is what secret-tool reads: it says so when that is not all, and keeps it.
const secretToolBuffer = 8192

// SecretTool is libsecret's secret-tool.
type SecretTool struct {
	Kept  map[string][]byte // by its attributes
	Calls []Call
	// Broken is what it says of a keyring out of reach.
	Broken string
}

// Run answers request as secret-tool does.
func (s *SecretTool) Run(_ context.Context, request process.Request) (process.Result, error) {
	s.Calls = append(s.Calls, Call{Args: request.Args, Stdin: request.Stdin})
	if s.Kept == nil {
		s.Kept = map[string][]byte{}
	}
	if s.Broken != "" {
		return process.Result{ExitCode: 1, Stderr: s.Broken}, nil
	}
	action, names := request.Args[0], request.Args[1:]
	if action == "store" {
		label, _ := strings.CutPrefix(names[0], "--label=")
		if label == names[0] {
			return process.Result{ExitCode: 2, Stderr: "secret-tool: must specify a label\n"}, nil
		}
		done := process.Result{}
		if len(request.Stdin) >= secretToolBuffer {
			done.Stderr = "secret-tool: password is too long\n"
		}
		s.Kept[strings.Join(names[1:], " ")] = slices.Clone(request.Stdin[:min(len(request.Stdin), secretToolBuffer)])
		return done, nil
	}
	secret, found := s.Kept[strings.Join(names, " ")]
	if !found {
		return process.Result{ExitCode: 1}, nil
	}
	if action == "clear" {
		delete(s.Kept, strings.Join(names, " "))
		return process.Result{}, nil
	}
	return process.Result{Stdout: string(secret)}, nil
}
