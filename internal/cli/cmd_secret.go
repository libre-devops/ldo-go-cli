package cli

import (
	"bytes"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/secretcommand"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/identity"
)

// The secret commands keep a password or token in the operating system's keychain. A
// profile names a kept secret (password_keychain, client_secret_keychain or
// token_keychain), so the config file never holds one and neither does the environment. Or it
// names a command that prints one (password_command and so on), which list shows too.

// typedLimit is about as much of one typed line as a terminal hands over at the least
// (macOS; Linux four times it). It drops the rest without a word.
const typedLimit = 1000

func secretCommand(rt *Runtime) *cobra.Command {
	group := newGroup("secret", "Passwords and tokens kept in Windows Credential Manager, the macOS keychain or the "+
		"Linux keyring, for a profile to name.")
	group.AddCommand(secretSetCommand(rt), secretGetCommand(rt), secretListCommand(rt), secretDeleteCommand(rt))
	return group
}

// secretName is a command's one argument, as the name of a secret.
func secretName(args []string) (string, error) { return args[0], keychain.CheckName(args[0]) }

func secretSetCommand(rt *Runtime) *cobra.Command {
	var stdin bool
	command := &cobra.Command{
		Use:   "set NAME",
		Short: "Save a secret under a name, asking for it without showing it.",
		Long: "Save a secret under a name, asking for it without showing it.\n\n" +
			"It goes in Windows Credential Manager, the macOS keychain or the Linux keyring, where only your own " +
			"account can read it, and replaces any saved under that name. Then name it in a profile, never the secret " +
			`itself: password_keychain = "snow-dev" for ServiceNow, token_keychain for Atlassian, client_secret_keychain ` +
			"for a Microsoft or ServiceNow app. An environment variable that a profile reads still wins. A secret that " +
			"a password manager keeps need not be saved here: a profile can give the command that prints it.\n\n" +
			"NAME is lowercase letters, digits, - and _.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := secretName(args)
			if err != nil {
				return err
			}
			var value string
			if stdin {
				value, err = pipedSecret(rt)
			} else {
				value, err = typedSecret(rt, name)
			}
			if err != nil {
				return err
			}
			if value != strings.TrimSpace(value) {
				rt.Console.Warn("the secret starts or ends with a space, which is kept")
			}
			store := rt.openKeychain(keychain.Options{})
			if err := store.Save(name, value); err != nil {
				return err
			}
			rt.Console.Note("Saved %s in %s. %s removes it.", name, store.Title(), brand.Suggest("secret delete "+name))
			return nil
		},
	}
	command.Flags().BoolVar(&stdin, "stdin", false, "Read the secret from standard input.")
	return command
}

func secretGetCommand(rt *Runtime) *cobra.Command {
	var common Common
	var raw bool
	command := &cobra.Command{
		Use:   "get NAME",
		Short: "Say whether a secret is saved, and where. The secret itself is shown only with --raw.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			name, err := secretName(args)
			if err != nil {
				return err
			}
			store := rt.openKeychain(keychain.Options{})
			value, found, err := store.Load(name)
			if err != nil {
				return err
			}
			if !found {
				return errs.NotFoundf("no secret is saved as %q in %s", name, store.Title()).
					WithHint("save it with %s", brand.Suggest("secret set "+name))
			}
			if raw {
				rt.Console.Println(value)
				return nil
			}
			return rt.Console.Emit(output, []string{"NAME", "SAVED", "KEPT IN"},
				[][]render.Cell{render.Cells(name, render.YesNo(&found), store.Title())},
				map[string]any{"name": name, "saved": true, "kept_in": store.Title()})
		},
	}
	common.AddShape(command)
	command.Flags().BoolVar(&raw, "raw", false, "Print only the secret, for piping.")
	return command
}

func secretListCommand(rt *Runtime) *cobra.Command {
	var common Common
	command := &cobra.Command{
		Use:   "list",
		Short: "List the secrets the config file's profiles name, and whether each is saved.",
		Long: "List the secrets the config file's profiles name, and whether each is saved.\n\n" +
			"It shows names only. FROM says what a command would use now: the environment variable, which wins when it " +
			"is set, the keychain, or the program that a setting such as password_command runs. That program is looked " +
			"for, not run.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			uses, err := secretUses(rt)
			if err != nil {
				return err
			}
			saved := savedSecrets(rt, uses)
			rows, records := make([][]render.Cell, 0, len(uses)), make([]any, 0, len(uses))
			for _, use := range uses {
				row, record := use.shown(rt.Env(use.variable) != "", saved[use.name], use.program(rt.Console))
				rows, records = append(rows, row), append(records, record)
			}
			if err := rt.Console.Emit(output, []string{"NAME", "SAVED", "PROFILE", "SETTING", "VARIABLE", "FROM"}, rows, records); err != nil {
				return err
			}
			if len(uses) == 0 {
				rt.Console.Note("No profile names a secret in the keychain, or a command that prints one. %s says how to.",
					brand.Suggest("secret set --help"))
			}
			return nil
		},
	}
	common.AddTable(command, "", false)
	return command
}

func secretDeleteCommand(rt *Runtime) *cobra.Command {
	return &cobra.Command{
		Use:   "delete NAME",
		Short: "Remove a saved secret from this machine. It does not change the password itself.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := secretName(args)
			if err != nil {
				return err
			}
			store := rt.openKeychain(keychain.Options{})
			removed, err := store.Delete(name)
			if err != nil {
				return err
			}
			if removed {
				rt.Console.Note("Removed %s from %s.", name, store.Title())
			} else {
				rt.Console.Note("No secret was saved as %s.", name)
			}
			return nil
		},
	}
}

// secretUse is a profile's setting that names a kept secret, or a command that prints one, and
// the variable that wins over it.
type secretUse struct {
	vendor, profile string
	// secret is password, client_secret or token.
	secret, variable string
	// name is what the secret is kept as, and command what prints it: a use has one of them.
	name    string
	command *secretcommand.Command
}

// setting is the key it is given by.
func (u secretUse) setting() string {
	if u.command != nil {
		return u.command.Setting
	}
	return u.secret + "_keychain"
}

// program is the name of the program the setting runs. It is empty, with a warning, when that
// would not be run, and when the setting names a secret instead.
func (u secretUse) program(console *render.Console) string {
	if u.command == nil {
		return ""
	}
	if _, err := u.command.Program(); err != nil {
		console.Warn("%s %s: %s", u.vendor, u.profile, errs.Explain(err))
		return ""
	}
	return u.command.ProgramName()
}

// shown is the setting as a row and a record: whether its variable is set, whether its secret
// is saved, nil when nothing could say, and the program it runs.
func (u secretUse) shown(variableSet bool, saved *bool, program string) ([]render.Cell, map[string]any) {
	record := map[string]any{"name": nil, "saved": nil, "vendor": u.vendor, "profile": u.profile,
		"setting": u.setting(), "variable": u.variable, "from": nil, "command": nil}
	name, isSaved, source := "-", "-", render.Coloured("nothing", "yellow")
	if u.command == nil {
		name, isSaved = u.name, render.YesNo(saved)
		record["name"] = u.name
	}
	if saved != nil {
		record["saved"] = *saved
	}
	if program != "" {
		record["command"] = program
	}
	switch {
	case variableSet:
		record["from"], source = "environment", render.Plain("environment")
	case saved != nil && *saved:
		record["from"], source = "keychain", render.Plain("keychain")
	case program != "":
		record["from"], source = "command", render.Plain(program)
	}
	return append(render.Cells(name, isSaved, u.vendor+" "+u.profile, u.setting(), u.variable), source), record
}

// secretUses are every secret the config file's profiles name.
func secretUses(rt *Runtime) ([]secretUse, error) {
	var found []secretUse
	ms, err := rt.OptionalMicrosoft()
	if err != nil {
		return nil, err
	}
	if ms != nil {
		for _, name := range ms.Names() {
			profile := ms.Profiles[name]
			found = append(found, secretUse{"microsoft", name, "client_secret", identity.SecretVariable,
				profile.ClientSecretKeychain, profile.ClientSecretCommand})
		}
	}
	snow, err := rt.SnowProfiles()
	if err != nil {
		return nil, err
	}
	for _, profile := range snow {
		found = append(found,
			secretUse{"servicenow", profile.Name, "password", profile.PasswordEnv, profile.PasswordKeychain, profile.PasswordCommand},
			secretUse{"servicenow", profile.Name, "client_secret", profile.ClientSecretEnv, profile.ClientSecretKeychain,
				profile.ClientSecretCommand})
	}
	sites, err := rt.AtlassianConfig()
	if err != nil {
		return nil, err
	}
	if sites != nil {
		for _, name := range sites.Names() {
			site := sites.Profiles[name]
			found = append(found, secretUse{"atlassian", name, "token", site.TokenEnv, site.TokenKeychain, site.TokenCommand})
		}
	}
	return slices.DeleteFunc(found, func(use secretUse) bool { return use.name == "" && use.command == nil }), nil
}

// savedSecrets is whether each secret in uses is saved: not there, with a warning, once the
// keychain cannot be read, since a variable can still stand in for it.
func savedSecrets(rt *Runtime, uses []secretUse) map[string]*bool {
	names := map[string]bool{}
	for _, use := range uses {
		if use.name != "" {
			names[use.name] = true
		}
	}
	found := map[string]*bool{}
	if len(names) == 0 {
		return found
	}
	store := rt.openKeychain(keychain.Options{})
	for _, name := range slices.Sorted(maps.Keys(names)) {
		_, saved, err := store.Load(name)
		if err != nil {
			rt.Console.Warn("%s", err)
			break
		}
		found[name] = &saved
	}
	return found
}

// typedSecret is the secret, typed or pasted when asked for.
func typedSecret(rt *Runtime, name string) (string, error) {
	if !rt.interactive() {
		return "", errs.Inputf("there is no terminal to ask for the secret on").
			WithHint("pipe it in: %s", brand.Suggest("secret set "+name+" --stdin"))
	}
	value, err := rt.ask("Secret to save as "+name, true)
	switch {
	case err != nil:
		return "", err
	// Ctrl+V does not paste in every terminal. Nothing shows at a hidden prompt, so what it
	// typed instead would be saved, and refused somewhere else later.
	case strings.ContainsFunc(value, func(character rune) bool { return character < ' ' || character == 0x7f }):
		return "", errs.Inputf("that has a control character in it, which is what Ctrl+V types in some terminals").
			WithHint("paste with a right click, Shift+Insert or Ctrl+Shift+V, or pipe it in with --stdin")
	case len(value) >= typedLimit:
		return "", errs.Inputf("that is long enough for the terminal to have cut it short").
			WithHint("pipe it in with --stdin, which takes all of it")
	}
	return value, nil
}

// pipedSecret is the secret on standard input, without the line ending after it.
func pipedSecret(rt *Runtime) (string, error) {
	if rt.StdinIsTerminal || rt.Stdin == nil {
		return "", errs.Inputf("nothing is piped in").WithHint("leave out --stdin to be asked for it")
	}
	piped, err := io.ReadAll(rt.Stdin)
	if err != nil {
		return "", errs.Inputf("cannot read what is piped in: %v", err)
	}
	piped = bytes.TrimPrefix(piped, []byte("\ufeff"))
	if !utf8.Valid(piped) {
		return "", errs.Inputf("what is piped in is not UTF-8 text")
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(piped), "\n"), "\r"), nil
}
