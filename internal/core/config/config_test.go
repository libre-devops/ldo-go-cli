package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

func write(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheSharedSettingsAreRead(t *testing.T) {
	path := write(t, `proxy = "127.0.0.1:3128"
no_proxy = "localhost, .corp.example"
ca_bundle = "~/certs/ca.pem"
[microsoft]
default_profile = "dev"
`)
	file, err := Load(path, []string{"microsoft"})
	if err != nil {
		t.Fatal(err)
	}
	if file.Proxy != "127.0.0.1:3128" || len(file.NoProxy) != 2 || file.NoProxy[1] != ".corp.example" {
		t.Fatalf("%+v", file)
	}
	if !strings.HasSuffix(file.CABundle, filepath.Join("certs", "ca.pem")) || strings.HasPrefix(file.CABundle, "~") {
		t.Fatalf("ca bundle %q", file.CABundle)
	}
	section, err := file.Section("microsoft")
	if err != nil || section["default_profile"] != "dev" {
		t.Fatalf("section %v, %v", section, err)
	}
	if missing, _ := file.Section("servicenow"); missing != nil {
		t.Fatal("a missing section")
	}
}

func TestMistakesFailLoudly(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "none.toml"), nil); !errs.Is(err, errs.ConfigNotFound) || errs.HintOf(err) == "" {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := Load(write(t, "proxy = "), nil); !errs.Is(err, errs.Config) {
		t.Fatalf("bad TOML: %v", err)
	}
	_, err := Load(write(t, "[microsfot]\n"), []string{"microsoft"})
	if !errs.Is(err, errs.Config) || !strings.Contains(err.Error(), "unknown key(s) microsfot") {
		t.Fatalf("typo: %v", err)
	}
	if _, err := Load(write(t, "microsoft = 3\n"), nil); err != nil {
		t.Fatal(err)
	}
	file, _ := Load(write(t, "microsoft = 3\n"), nil)
	if _, err := file.Section("microsoft"); !errs.Is(err, errs.Config) {
		t.Fatal("a section that is not a table")
	}
}

func TestFieldReaders(t *testing.T) {
	data := Table{"id": "7C917DB0-71F2-438E-9554-388FFCAB8764", "bad": "x", "url": "https://x.example/",
		"plain": "http://x.example", "n": 3, "list": []any{"a", " b "}}
	if got, err := GUID(data, "id", "w"); err != nil || got != "7c917db0-71f2-438e-9554-388ffcab8764" {
		t.Fatalf("guid %q %v", got, err)
	}
	if _, err := GUID(data, "bad", "w"); err == nil {
		t.Fatal("bad guid")
	}
	if got, _ := GUID(data, "missing", "w"); got != "" {
		t.Fatal("missing guid")
	}
	if got, err := HTTPSURL(data, "url", "w"); err != nil || got != "https://x.example" {
		t.Fatalf("url %q %v", got, err)
	}
	if _, err := HTTPSURL(data, "plain", "w"); err == nil {
		t.Fatal("plain http")
	}
	if _, err := Text(data, "n", "w"); err == nil {
		t.Fatal("a number as text")
	}
	if got, err := List(data, "list", "w"); err != nil || got[1] != "b" {
		t.Fatalf("list %v %v", got, err)
	}
	if err := CheckName("Prod", "w"); err == nil {
		t.Fatal("upper case name")
	}
	if err := CheckName("prod-tenant_2", "w"); err != nil {
		t.Fatal(err)
	}
}

func TestASecretPutWhereItsNameGoesIsRefusedAndNotRepeated(t *testing.T) {
	data := Table{"name": " snow-dev ", "secret": "Hunter2!", "empty": "", "number": 7, "long": strings.Repeat("x", 65)}
	if got, err := KeychainName(data, "name", "w"); err != nil || got != "snow-dev" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := KeychainName(data, "missing", "w"); err != nil || got != "" {
		t.Errorf("%q %v", got, err)
	}
	for _, key := range []string{"secret", "empty", "number", "long"} {
		got, err := KeychainName(data, key, "w")
		found := errs.As(err)
		if got != "" || found == nil || found.Kind != errs.Config || !strings.HasPrefix(found.Message, "w: "+key+" must be ") {
			t.Fatalf("%s: %q %v", key, got, err)
		}
		if strings.Contains(found.Message+found.Hint, "Hunter2!") || strings.Contains(found.Message, "xxx") {
			t.Errorf("%s was repeated: %v", key, err)
		}
	}
	if _, err := KeychainName(data, "secret", "w"); !strings.Contains(errs.HintOf(err), "secret set NAME") {
		t.Error(errs.HintOf(err))
	}
}

func TestACommandIsAListOfWordsAndNeverTextForAShell(t *testing.T) {
	seen := 0
	for _, shared := range sharedcases.Cases(t, "secret-command") {
		if sharedcases.Text(shared, "kind") != "setting" {
			continue
		}
		seen++
		value, _ := shared.Get("value")
		command, err := SecretCommand(Table{"token_command": value}, "token_command", "here", "config.toml")
		if valid, _ := shared.Get("valid"); valid != true {
			if command != nil || !errs.Is(err, errs.Config) || !strings.HasPrefix(err.Error(), "here: token_command must be a list") {
				t.Errorf("%s: %v %v", sharedcases.Name(shared), command, err)
			}
			continue
		}
		if err != nil || command.Setting != "token_command" || command.Config != "config.toml" || !reflect.DeepEqual(anys(command.Words), value) {
			t.Errorf("%s: %v %v", sharedcases.Name(shared), command, err)
		}
	}
	if seen < 10 {
		t.Errorf("only %d cases", seen)
	}
}

func anys(words []string) []any {
	all := make([]any, len(words))
	for index, word := range words {
		all[index] = word
	}
	return all
}

func TestWhatCannotBeACommandMayBeTheSecretSoItIsNotRepeated(t *testing.T) {
	if command, err := SecretCommand(Table{}, "token_command", "here", ""); command != nil || err != nil {
		t.Error(command, err)
	}
	_, err := SecretCommand(Table{"token_command": "hunter2"}, "token_command", "here", "")
	if err == nil || strings.Contains(err.Error()+errs.HintOf(err), "hunter2") {
		t.Error(err, errs.HintOf(err))
	}
	command, err := SecretCommand(Table{"token_command": []any{"hunter2"}}, "token_command", "here", "")
	if shown := fmt.Sprintf("%v %+v %#v", command, command, command); err != nil || strings.Contains(shown, "hunter2") {
		t.Error(shown, err)
	}
}

func TestASecretIsInTheKeychainOrFromACommandAndNotBoth(t *testing.T) {
	both := Table{"token_command": []any{"op"}, "token_keychain": "jira"}
	_, err := SecretCommand(both, "token_command", "here", "")
	if !errs.Is(err, errs.Config) || err.Error() != "here: set token_keychain or token_command, not both" {
		t.Error(err)
	}
}
