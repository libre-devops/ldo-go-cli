package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/keychainfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/snowfake"
)

// keptSecrets is a config file whose profiles name secrets in the keychain, one of each kind.
const keptSecrets = `
[microsoft.profiles.soc-app]
tenant_id = "` + testTenant + `"
auth = "client-secret"
client_id = "44444444-4444-4444-4444-444444444444"
client_secret_keychain = "soc-app"

[microsoft.profiles.me]
tenant_id = "` + testTenant + `"

[servicenow.profiles.dev]
instance = "` + snowfake.Instance + `"
auth = "basic"
username = "` + snowfake.Username + `"
password_keychain = "snow-dev"

[atlassian.profiles.site]
site = "https://example.atlassian.net"
email = "ana@corp.example"
token_keychain = "jira"
`

// answering has someone at the terminal who answers every question with answer, and is what
// they were asked.
func (h *harness) answering(answer string) *[]string {
	asked := &[]string{}
	h.rt.Interactive = func() bool { return true }
	h.rt.Ask = func(question string, hide bool) (string, error) {
		if !hide {
			h.t.Errorf("%q was asked where the answer shows", question)
		}
		*asked = append(*asked, question)
		return answer, nil
	}
	return asked
}

// neverShown fails the test when anything the last run wrote has a secret in it.
func (h *harness) neverShown(secrets ...string) {
	h.t.Helper()
	for _, secret := range secrets {
		if strings.Contains(h.out.String()+h.err.String(), secret) {
			h.t.Errorf("%q was shown:\n%s%s", secret, h.out, h.err)
		}
	}
}

func TestSecretSetAsksForTheSecretHiddenAndNeverShowsIt(t *testing.T) {
	h := newHarness(t, nil)
	asked := h.answering("p4ss-word")
	h.ok("secret", "set", "snow-dev", "-vv")
	if !slices.Equal(*asked, []string{"Secret to save as snow-dev"}) || h.keychain.Saved["snow-dev"] != "p4ss-word" {
		t.Error(*asked, h.keychain.Saved)
	}
	contains(t, h.err.String(), "Saved snow-dev in the test keychain. 'ldo-go secret delete snow-dev' removes it.")
	h.neverShown("p4ss-word")
}

func TestSecretSetReadsStandardInputWithoutTheLineEnding(t *testing.T) {
	for piped, want := range map[string]string{
		"a token\r\n":              "a token",
		"  a token \n":             "  a token ",
		"pässwörd 密\n":             "pässwörd 密",
		"\ufeffpässwörd 密\r\n":     "pässwörd 密",
		"-----END KEY-----\n\r\n":  "-----END KEY-----\n",
		"no line ending":           "no line ending",
		strings.Repeat("x", 2_000): strings.Repeat("x", 2_000),
	} {
		h := newHarness(t, nil)
		h.stdin = piped
		h.ok("secret", "set", "jira", "--stdin", "-vv")
		if got := h.keychain.Saved["jira"]; got != want {
			t.Errorf("%q was saved as %q", piped, got)
		}
		if warned := strings.Contains(h.err.String(), "starts or ends with a space"); warned != (want != strings.TrimSpace(want)) {
			t.Errorf("%q: %s", piped, h.err)
		}
		h.neverShown(strings.TrimSpace(want))
	}
}

func TestSecretSetRefusesWhatATerminalMayHaveChanged(t *testing.T) {
	for _, test := range []struct {
		name, typed, why, hint string
	}{
		{"what Ctrl+V types where it does not paste", "\x16", "Ctrl+V", "Shift+Insert"},
		{"a delete character", "p4ss\x7f", "control character", "--stdin"},
		{"a line a terminal may have cut", strings.Repeat("x", 1000), "cut it short", "--stdin"},
		{"the same in characters of two bytes", strings.Repeat("£", 500), "cut it short", "--stdin"},
	} {
		h := newHarness(t, nil)
		h.answering(test.typed)
		h.fails(ExitError, "secret", "set", "jira")
		if found := errs.As(h.ended); found == nil || found.Kind != errs.Input || !strings.Contains(found.Message, test.why) ||
			!strings.Contains(found.Hint, test.hint) {
			t.Errorf("%s: %v", test.name, h.ended)
		}
		if len(h.keychain.Saved)+len(h.keychain.Asked) > 0 {
			t.Errorf("%s reached the keychain", test.name)
		}
	}
	h := newHarness(t, nil)
	h.answering(strings.Repeat("x", 999))
	h.ok("secret", "set", "jira")
	if len(h.keychain.Saved["jira"]) != 999 {
		t.Error("a secret a terminal gives whole was refused")
	}
}

func TestSecretSetRefusesWhatItCannotSave(t *testing.T) {
	for _, test := range []struct {
		args  []string
		stdin string
		why   string
	}{
		{[]string{"snow-dev"}, "piped", "there is no terminal to ask for the secret on"},
		{[]string{"snow-dev", "--stdin"}, "", "nothing is piped in"},
		{[]string{"snow-dev", "--stdin"}, "p\xe4ss\n", "is not UTF-8 text"},
		{[]string{"Snow Dev", "--stdin"}, "x", "a secret's name is lowercase letters"},
		{[]string{"../jira", "--stdin"}, "x", "a secret's name is lowercase letters"},
	} {
		h := newHarness(t, nil)
		h.stdin = test.stdin
		h.fails(ExitError, append([]string{"secret", "set"}, test.args...)...)
		if !errs.Is(h.ended, errs.Input) || !strings.Contains(h.ended.Error(), test.why) {
			t.Errorf("%v: %v", test.args, h.ended)
		}
		if len(h.keychain.Saved)+len(h.keychain.Asked) > 0 {
			t.Errorf("%v reached the keychain", test.args)
		}
	}
}

func TestSecretSetNeverSavesAnEmptySecret(t *testing.T) {
	h := newHarness(t, nil)
	windows := &keychainfake.CredentialManager{Kept: map[string]keychainfake.Entry{}}
	h.rt.Keychain = func(options keychain.Options) keychain.Store {
		options.GOOS, options.Credentials = "windows", windows
		return keychain.Open(options)
	}
	h.stdin = "\n"
	contains(t, h.fails(ExitError, "secret", "set", "jira", "--stdin"), "the secret is empty")
	if len(windows.Kept) > 0 {
		t.Error(windows.Kept)
	}
}

func TestSecretGetSaysItIsSavedAndShowsItOnlyWhenAskedTo(t *testing.T) {
	h := newHarness(t, nil)
	h.keychain.Saved["snow-dev"] = "pässwörd 密"
	contains(t, h.ok("secret", "get", "snow-dev", "-vv"), "snow-dev", "yes", "the test keychain")
	h.neverShown("pässwörd")
	var record map[string]any
	if err := json.Unmarshal([]byte(h.ok("secret", "get", "snow-dev", "-o", "json")), &record); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"name": "snow-dev", "saved": true, "kept_in": "the test keychain"}; !reflect.DeepEqual(record, want) {
		t.Error(record)
	}
	if raw := h.ok("secret", "get", "snow-dev", "--raw"); raw != "pässwörd 密\n" {
		t.Errorf("%q", raw)
	}
	h.fails(ExitError, "secret", "get", "jira")
	if found := errs.As(h.ended); found.Kind != errs.NotFound || !strings.Contains(found.Hint, "secret set jira") {
		t.Error(h.ended)
	}
}

func TestSecretDeleteRemovesItAndSaysWhenThereWasNone(t *testing.T) {
	h := newHarness(t, nil)
	h.keychain.Saved["snow-dev"] = "p4ss-word"
	h.ok("secret", "delete", "snow-dev")
	contains(t, h.err.String(), "Removed snow-dev from the test keychain.")
	h.ok("secret", "delete", "snow-dev")
	contains(t, h.err.String(), "No secret was saved as snow-dev.")
}

func TestSecretListSaysWhereEachProfilesSecretComesFrom(t *testing.T) {
	h := newHarness(t, nil)
	h.config(keptSecrets)
	h.keychain.Saved = map[string]string{"snow-dev": "p4ss-word", "soc-app": "app-secret"}
	h.env["AZURE_CLIENT_SECRET"] = "from-the-pipeline"
	rows := h.listed()
	want := []map[string]any{
		{"name": "soc-app", "saved": true, "vendor": "microsoft", "profile": "soc-app", "setting": "client_secret_keychain",
			"variable": "AZURE_CLIENT_SECRET", "from": "environment", "command": nil},
		{"name": "snow-dev", "saved": true, "vendor": "servicenow", "profile": "dev", "setting": "password_keychain",
			"variable": "SNOW_INSTANCE_PASSWORD", "from": "keychain", "command": nil},
		{"name": "jira", "saved": false, "vendor": "atlassian", "profile": "site", "setting": "token_keychain",
			"variable": "JIRA_TOKEN", "from": nil, "command": nil},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Error(rows)
	}
	contains(t, h.ok("secret", "list", "-vv"), "servicenow dev", "nothing")
	h.neverShown("p4ss-word", "app-secret", "from-the-pipeline")
}

// listed is what secret list writes as JSON.
func (h *harness) listed() []map[string]any {
	h.t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(h.ok("secret", "list", "-o", "json")), &rows); err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func TestSecretListStillSaysWhatTheEnvironmentHoldsWithTheKeychainOutOfReach(t *testing.T) {
	h := newHarness(t, nil)
	h.config(keptSecrets)
	h.keychain.Err = errs.Authf("cannot read the test keychain: it is locked")
	h.env["JIRA_TOKEN"] = "t"
	for _, row := range h.listed() {
		if row["saved"] != nil || (row["from"] == "environment") != (row["name"] == "jira") {
			t.Error(row)
		}
	}
	if strings.Count(h.err.String(), "it is locked") != 1 {
		t.Error(h.err)
	}
}

func TestSecretListWithoutAnyNeverOpensTheKeychain(t *testing.T) {
	h := newHarness(t, nil)
	h.rt.Keychain = func(keychain.Options) keychain.Store {
		t.Error("the keychain was opened")
		return h.keychain
	}
	if out := h.ok("secret", "list", "-o", "json"); out != "[]\n" {
		t.Errorf("%q", out)
	}
	contains(t, h.err.String(), "No profile names a secret in the keychain, or a command that prints one.",
		"'ldo-go secret set --help' says how to.")
}

func TestACommandUsesTheSecretItsProfileNames(t *testing.T) {
	h := newHarness(t, snowfake.New().Handler)
	h.config(keptSecrets)
	h.keychain.Saved["snow-dev"] = snowfake.Password
	contains(t, h.ok("snow", "whoami", "-p", "dev", "-vv"), "Ana Analyst")
	h.neverShown(snowfake.Password)
	delete(h.keychain.Saved, "snow-dev")
	h.fails(ExitError, "snow", "whoami", "-p", "dev")
	if found := errs.As(h.ended); found.Kind != errs.Auth || !strings.Contains(found.Message, `no secret is saved as "snow-dev"`) ||
		!strings.Contains(found.Hint, "secret set snow-dev") || !strings.Contains(found.Hint, "SNOW_INSTANCE_PASSWORD") {
		t.Error(h.ended)
	}
	// The variable wins, and the keychain is then left alone.
	h.env["SNOW_INSTANCE_PASSWORD"] = snowfake.Password
	h.keychain.Err = errs.Authf("cannot read the test keychain: it is locked")
	h.keychain.Asked = nil
	contains(t, h.ok("snow", "whoami", "-p", "dev"), "Ana Analyst")
	if len(h.keychain.Asked) > 0 {
		t.Error(h.keychain.Asked)
	}
}

// twoServiceNows is a config file with a profile for each way of signing in to ServiceNow, whose
// secrets are where the two settings say.
func twoServiceNows(password, secret string) string {
	return `
[servicenow.profiles.basic]
instance = "` + snowfake.Instance + `"
auth = "basic"
username = "ana"
` + password + `

[servicenow.profiles.app]
instance = "` + snowfake.Instance + `"
client_id = "` + snowfake.ClientID + `"
` + secret + `
`
}

func TestProfilesNeverReadsASecretToSayWhoIsSignedIn(t *testing.T) {
	stops, ran := commandfake.Touching(t)
	for _, text := range []string{
		twoServiceNows(`password_keychain = "snow-dev"`, `client_secret_keychain = "snow-app"`),
		twoServiceNows("password_command = "+commandfake.TOML(stops), "client_secret_command = "+commandfake.TOML(stops)),
	} {
		h := newHarness(t, nil)
		h.rt.ConfigPath = commandfake.OwnConfig(t, text)
		h.rt.Keychain = func(keychain.Options) keychain.Store {
			t.Error("the keychain was opened")
			return h.keychain
		}
		signedIn := func() map[any]any {
			var rows []map[string]any
			if err := json.Unmarshal([]byte(h.ok("profiles", "-o", "json")), &rows); err != nil {
				t.Fatal(err)
			}
			found := map[any]any{}
			for _, row := range rows {
				found[row["name"]] = row["signed_in"]
			}
			return found
		}
		if found := signedIn(); !reflect.DeepEqual(found, map[any]any{"basic": nil, "app": nil}) {
			t.Error(found)
		}
		h.env["SNOW_INSTANCE_PASSWORD"], h.env["SNOW_CLIENT_SECRET"] = "p", "s"
		if found := signedIn(); !reflect.DeepEqual(found, map[any]any{"basic": true, "app": false}) {
			t.Error(found)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a command was run")
	}
}

// Commands that print a secret ----------------------------------------------------------

// withCommands is a config file whose profiles have a command each, and one that names a kept
// secret.
func withCommands(password, token []string) string {
	return `
[servicenow.profiles.dev]
instance = "` + snowfake.Instance + `"
auth = "basic"
username = "` + snowfake.Username + `"
password_command = ` + commandfake.TOML(password) + `

[servicenow.profiles.prod]
instance = "` + snowfake.Instance + `"
auth = "basic"
username = "ana"
password_env = "PROD_PASSWORD"
password_keychain = "snow-prod"

[atlassian.profiles.site]
site = "https://example.atlassian.net"
email = "ana@corp.example"
token_command = ` + commandfake.TOML(token) + `
`
}

func TestSecretListShowsTheProgramACommandWouldRunWithoutRunningIt(t *testing.T) {
	stops, ran := commandfake.Touching(t)
	h := newHarness(t, nil)
	h.rt.ConfigPath = commandfake.OwnConfig(t, withCommands(append(stops, "op://Work/ServiceNow"), []string{"no-such-program", "x"}))
	h.keychain.Saved["snow-prod"] = "p4ss-word"
	name := filepath.Base(stops[0])
	rows := h.listed()
	warned := h.err.String()
	want := []map[string]any{
		{"name": nil, "saved": nil, "vendor": "servicenow", "profile": "dev", "setting": "password_command",
			"variable": "SNOW_INSTANCE_PASSWORD", "from": "command", "command": name},
		{"name": "snow-prod", "saved": true, "vendor": "servicenow", "profile": "prod", "setting": "password_keychain",
			"variable": "PROD_PASSWORD", "from": "keychain", "command": nil},
		{"name": nil, "saved": nil, "vendor": "atlassian", "profile": "site", "setting": "token_command",
			"variable": "JIRA_TOKEN", "from": nil, "command": nil},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Error(rows)
	}
	contains(t, warned, "atlassian site: the program that token_command starts with was not found")
	h.neverShown("no-such-program", "op://") // the first may be the secret, put there by mistake
	table := h.ok("secret", "list")
	for _, line := range strings.Split(table, "\n") {
		if strings.Contains(line, "servicenow dev") &&
			!slices.Equal(strings.Fields(line), []string{"-", "-", "servicenow", "dev", "password_command", "SNOW_INSTANCE_PASSWORD", name}) {
			t.Error(line)
		}
	}
	contains(t, table, "servicenow dev", "nothing")
	h.neverShown("no-such-program", "op://", "p4ss-word")
	h.env["JIRA_TOKEN"] = "t"
	if rows := h.listed(); rows[2]["from"] != "environment" {
		t.Error(rows[2])
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command was run")
	}
}

func TestACommandUsesWhatTheProfilesCommandPrints(t *testing.T) {
	text := withCommands(commandfake.Printing(t, snowfake.Password), []string{"op"})
	h := newHarness(t, snowfake.New().Handler)
	h.rt.ConfigPath = commandfake.OwnConfig(t, text)
	contains(t, h.ok("snow", "whoami", "-p", "dev", "-vv"), "Ana Analyst")
	h.neverShown(snowfake.Password)
	// The same file somewhere else is not your own, so what it names is not run.
	h.rt.ConfigPath = filepath.Join(t.TempDir(), "copy.toml")
	h.config(text)
	h.fails(ExitError, "snow", "whoami", "-p", "dev")
	if !errs.Is(h.ended, errs.Config) || !strings.Contains(h.ended.Error(), "only run from your own config file") {
		t.Error(h.ended)
	}
	h.ok("secret", "list")
	contains(t, h.err.String(), "only run from your own config file")
}
