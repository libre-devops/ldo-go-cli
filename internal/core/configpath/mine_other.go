//go:build !windows

package configpath

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// windowsDrive is what WSL calls a Windows drive among what is mounted.
const windowsDrive = "drvfs"

// system is what a file is checked against: your account, the groups there are, and what Linux
// has mounted. A test has one of its own.
type system struct {
	uid            int
	groups, mounts string
}

var thisSystem = system{uid: os.Getuid(), groups: "/etc/group", mounts: "/proc/self/mounts"}

// requireMine is a Config error when an account other than yours can change the file at path.
func (s system) requireMine(path, setting string) error {
	details, err := os.Stat(path)
	if err != nil {
		return errs.Configf("cannot read %s: %v", path, err)
	}
	owner, group := ownersOf(details)
	if owner != 0 && owner != s.uid {
		return errs.Configf("%s is not run, because %s belongs to another account", setting, path).
			WithHint("use a config file of your own, or give the secret in an environment variable")
	}
	if s.othersCanChange(details.Mode(), group) && !s.onAWindowsDrive(path) {
		return errs.Configf("%s is not run, because other accounts can change %s", setting, path).
			WithHint("let only yourself write to it: chmod go-w %s", util.ShellQuote(path))
	}
	return nil
}

func ownersOf(details os.FileInfo) (user, group int) {
	held := details.Sys().(*syscall.Stat_t)
	return int(held.Uid), int(held.Gid)
}

func (s system) othersCanChange(mode os.FileMode, group int) bool {
	return mode&0o002 != 0 || mode&0o020 != 0 && !s.isOwnGroup(group)
}

// isOwnGroup reports whether a group is the one that Linux makes for each person, with their
// name and nobody else in it. A new file of theirs is writable by it on Ubuntu, among others.
func (s system) isOwnGroup(number int) bool {
	me, err := user.LookupId(strconv.Itoa(s.uid))
	if err != nil {
		return false
	}
	listed, err := os.ReadFile(s.groups)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(listed)) {
		// Its name, a password, its number, and its members.
		parts := strings.Split(strings.TrimSpace(line), ":")
		if len(parts) != 4 || parts[2] != strconv.Itoa(number) {
			continue
		}
		others := func(member string) bool { return member != "" && member != me.Username }
		return parts[0] == me.Username && !slices.ContainsFunc(strings.Split(parts[3], ","), others)
	}
	return false
}

// octal is how a space, among others, is written in the name of a folder that is mounted.
var octal = regexp.MustCompile(`\\[0-7]{3}`)

// onAWindowsDrive reports whether path is on a Windows drive seen from WSL. There every file
// looks open to everyone, and chmod changes nothing: it is Windows that says who can write to
// it.
func (s system) onAWindowsDrive(path string) bool {
	listed, err := os.ReadFile(s.mounts)
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	nearest, windows := "", false
	for line := range strings.Lines(string(listed)) {
		device, rest, _ := strings.Cut(line, " ")
		folder, details, _ := strings.Cut(rest, " ")
		folder = octal.ReplaceAllStringFunc(folder, func(code string) string {
			char, _ := strconv.ParseUint(code[1:], 8, 8)
			return string([]byte{byte(char)})
		})
		// A later mount on the same folder hides an earlier one.
		if within(path, folder) && len(folder) >= len(nearest) {
			nearest, windows = folder, strings.Contains(device+" "+details, windowsDrive)
		}
	}
	return windows
}

// within reports whether path is folder, or somewhere under it.
func within(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
}
