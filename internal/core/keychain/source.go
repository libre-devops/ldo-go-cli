package keychain

import (
	"log/slog"
	"os"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/secretcommand"
)

// Opener opens a store, as Open does. Nothing is read until a secret is asked for. A command
// gives one that ends with the run, and a test one with no keychain behind it.
type Opener func(Options) Store

// Store is the store open gives for options, and Open's when open is nil.
func (open Opener) Store(options Options) Store {
	if open == nil {
		return Open(options)
	}
	return open(options)
}

// Source is where a profile's secrets come from: an environment variable, else the keychain or
// a command.
type Source struct {
	// Getenv reads the environment; os.Getenv when nil.
	Getenv func(string) string
	// Open opens the keychain, only when a profile names a secret and its variable is not set.
	Open Opener
	// Commands runs the command that a profile gives, only when its variable is not set.
	Commands secretcommand.Runner
}

// Find is a profile's secret: from variable, else what command prints or the one kept as name,
// when the profile gives either. It is empty when it gives none, and an Auth error when it is
// not where the profile says.
func (s Source) Find(variable, name string, command *secretcommand.Command) (string, error) {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	value := getenv(variable)
	if value != "" && (name != "" || command != nil) {
		slog.Info("an environment variable is used, not the keychain or command the profile names: " +
			brand.Suggest("secret list") + " says so")
	}
	if value == "" && command != nil {
		return s.Commands.Read(*command)
	}
	if value != "" || name == "" {
		return value, nil
	}
	kept, found, err := s.Open.Store(Options{Service: Service}).Load(name)
	if err == nil && !found {
		err = errs.Authf("no secret is saved as %q", name).
			WithHint("save it with %s, or set %s", brand.Suggest("secret set "+name), variable)
	}
	return kept, err
}
