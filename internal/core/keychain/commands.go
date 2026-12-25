package keychain

import (
	"context"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// asked is a store reached through a command, which is given a secret on standard input only.
type asked struct {
	ctx     context.Context
	command *process.Command
	service string
	title   string
	hint    string
}

// ask runs the command: not being able to is a failure of the keychain.
func (a *asked) ask(action string, stdin []byte, args ...string) (process.Result, error) {
	done, err := a.command.Exchange(a.ctx, stdin, args...)
	if own := errs.As(err); own != nil {
		hint := own.Hint
		if hint == "" {
			hint = a.hint
		}
		return done, errs.Authf("cannot %s %s: %s", action, a.title, own.Message).WithHint("%s", hint)
	}
	return done, err
}

func (a *asked) turn() func() { return func() {} }

func (a *asked) refused(action, why string) error {
	return errs.Authf("cannot %s %s: %s", action, a.title, why).WithHint("%s", a.hint)
}

// macOS ------------------------------------------------------------------------------

// macNotFound is what security ends with when there is no such entry: the last byte of the
// keychain's own error, as every refusal is. It gives those without a word when it reads.
const macNotFound = 44

var macRefusals = map[int]string{
	36:  "it is locked, and nobody can be asked to unlock it here",
	51:  "it was not unlocked",
	128: "you did not allow it",
}

var (
	hexPairs     = regexp.MustCompile(`\A(?:[0-9a-f]{2})+\z`)
	writtenAsHex = regexp.MustCompile(`(?m)^password: 0x`)
)

// macKeychain is the login keychain, through security.
type macKeychain struct{ asked }

func newMac(options Options) Store {
	const title = "the macOS keychain"
	command := &process.Command{Name: "security", Executable: "/usr/bin/security", Runner: options.Runner}
	kept := &macKeychain{asked{ctx: options.Context, command: command, service: options.Service, title: title,
		hint: "over SSH the login keychain is locked: 'security unlock-keychain' unlocks it, or " + options.Instead}}
	// security takes 4,095 characters of a line as one command, and the rest as another. The
	// secret is two for each byte, which leaves room for the rest of the command.
	return &store{kept: kept, title: title, limit: 1900}
}

func (m *macKeychain) readBack(name string) ([]byte, bool, error) { return m.read(name) }

func (m *macKeychain) names(name string) []string { return []string{"-s", m.service, "-a", name} }

func (m *macKeychain) read(name string) ([]byte, bool, error) {
	done, err := m.ask("read", nil, append(append([]string{"find-generic-password"}, m.names(name)...), "-w")...)
	switch {
	case err != nil:
		return nil, false, err
	case done.ExitCode == macNotFound:
		return nil, false, nil
	case done.ExitCode != 0:
		return nil, false, m.refused("read", macReason(done))
	}
	shown := strings.TrimSuffix(done.Stdout, "\n")
	isHex, err := m.isHex(name, shown)
	if err != nil {
		return nil, false, err
	}
	if isHex {
		data, err := hex.DecodeString(shown)
		return data, true, err
	}
	return []byte(shown), true, nil
}

// isHex reports whether shown is a secret's bytes in hexadecimal, which is how security
// writes one with anything but plain ASCII in it, and does not say so. A secret can also
// look like that and be plain. Asked for the entry's details, it marks which.
func (m *macKeychain) isHex(name, shown string) (bool, error) {
	if !hexPairs.MatchString(shown) {
		return false, nil
	}
	done, err := m.ask("read", nil, append(append([]string{"find-generic-password"}, m.names(name)...), "-g")...)
	if err != nil {
		return false, err
	}
	if done.ExitCode != 0 { // its error has the secret in it, so is not repeated
		return false, m.refused("read", macReason(process.Result{ExitCode: done.ExitCode}))
	}
	return writtenAsHex.MatchString(done.Stderr), nil
}

func (m *macKeychain) write(name string, data []byte) error {
	// In interactive mode the command itself, and so the secret, is read from standard input.
	// Hexadecimal needs no quotes, whatever is in it.
	command := append(append([]string{"add-generic-password", "-U"}, m.names(name)...), "-X", hex.EncodeToString(data))
	done, err := m.ask("write to", []byte(strings.Join(command, " ")+"\n"), "-i")
	if err != nil {
		return err
	}
	if done.ExitCode != 0 {
		return m.refused("write to", macReason(done))
	}
	return nil
}

func (m *macKeychain) remove(name string) (bool, error) {
	done, err := m.ask("write to", nil, append([]string{"delete-generic-password"}, m.names(name)...)...)
	if err != nil {
		return false, err
	}
	if done.ExitCode != 0 && done.ExitCode != macNotFound {
		return false, m.refused("write to", macReason(done))
	}
	return done.ExitCode == 0, nil
}

func macReason(done process.Result) string {
	if known, ok := macRefusals[done.ExitCode]; ok {
		return known
	}
	return said(done.Stderr, done.ExitCode)
}

// said is a command's message on one line, or its exit code when it has none.
func said(message string, code int) string {
	if joined := strings.Join(strings.Fields(message), " "); joined != "" {
		return joined
	}
	return "exit code " + strconv.Itoa(code)
}

// Linux ------------------------------------------------------------------------------

// secretService is the Secret Service of a Linux desktop, through secret-tool.
type secretService struct{ asked }

func newLinux(options Options) Store {
	const title = "the system keyring"
	hint := "it needs secret-tool (libsecret-tools on Debian and Ubuntu, libsecret on Fedora and " +
		"RHEL) and a keyring that is running and unlocked, such as GNOME Keyring: without " +
		"them, " + options.Instead
	command := &process.Command{Name: "secret-tool", InstallHint: hint, Runner: options.Runner, LookPath: options.LookPath}
	kept := &secretService{asked{ctx: options.Context, command: command, service: options.Service, title: title, hint: hint}}
	// secret-tool reads 8,192 bytes, and keeps what it read of a longer one.
	return &store{kept: kept, title: title, limit: 8191}
}

func (l *secretService) readBack(name string) ([]byte, bool, error) { return l.read(name) }

// names are the attributes the keyring packages of Python and Go use.
func (l *secretService) names(name string) []string {
	return []string{"service", l.service, "username", name}
}

func (l *secretService) read(name string) ([]byte, bool, error) {
	done, err := l.ask("read", nil, append([]string{"lookup"}, l.names(name)...)...)
	switch {
	case err != nil:
		return nil, false, err
	case done.ExitCode == 0:
		return []byte(done.Stdout), true, nil
	case strings.TrimSpace(done.Stderr) != "":
		return nil, false, l.refused("read", linuxReason(done))
	}
	return nil, false, nil // it had nothing to say: there is no such secret
}

func (l *secretService) write(name string, data []byte) error {
	args := append([]string{"store", "--label=" + l.service + ": " + name}, l.names(name)...)
	done, err := l.ask("write to", data, args...)
	if err != nil {
		return err
	}
	if done.ExitCode != 0 {
		return l.refused("write to", linuxReason(done))
	}
	return nil
}

func (l *secretService) remove(name string) (bool, error) {
	if _, found, err := l.read(name); err != nil || !found {
		return false, err
	}
	done, err := l.ask("write to", nil, append([]string{"clear"}, l.names(name)...)...)
	if err != nil {
		return false, err
	}
	if done.ExitCode != 0 {
		return false, l.refused("write to", linuxReason(done))
	}
	return true, nil
}

// linuxReason is secret-tool's own message, without what the libraries under it may write
// around that.
func linuxReason(done process.Result) string {
	var own []string
	for _, line := range strings.Split(done.Stderr, "\n") {
		if text, found := strings.CutPrefix(line, "secret-tool: "); found {
			own = append(own, text)
		}
	}
	if len(own) > 0 {
		return said(strings.Join(own, " "), done.ExitCode)
	}
	return said(done.Stderr, done.ExitCode)
}
