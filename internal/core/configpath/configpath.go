// Package configpath is where the config file is, and whether it is your own.
//
// A setting such as password_command starts a program, so it is taken only from the config
// file in its usual place: one given with --config or LDO_CONFIG may be somebody else's.
package configpath

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// Default is where the config file lives when no explicit path is given.
func Default() string {
	if override := os.Getenv(brand.ConfigEnv); override != "" {
		return ExpandHome(override)
	}
	return Own()
}

// Own is the config file's usual place, whatever LDO_CONFIG says.
func Own() string { return filepath.Join(base(), brand.ConfigDir, "config.toml") }

func base() string {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return appData
		}
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "AppData", "Roaming")
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return xdg
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}

// ExpandHome is path with a leading ~ made the home folder.
func ExpandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[1:])
		}
	}
	return path
}

// RequireOwn is a Config error unless the config file at path may start a program, as its
// setting asks: it is the one in the usual place, and no other account can change it, which
// ssh asks of its config file too.
func RequireOwn(path, setting string) error {
	if own := Own(); !sameFile(path, own) {
		return errs.Configf("%s is only run from your own config file, and %s is another", setting, path).
			WithHint("put the profile in %s, or give the secret in an environment variable", own)
	}
	return thisSystem.requireMine(path, setting)
}

func sameFile(path, other string) bool {
	first, err := os.Stat(path)
	if err != nil {
		return false
	}
	second, err := os.Stat(other)
	return err == nil && os.SameFile(first, second)
}
