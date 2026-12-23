package copilot

import (
	"reflect"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

func TestAPathIsWrittenAsAJSONPath(t *testing.T) {
	for want, path := range map[string]value.Path{
		"$": {}, "$.copilotAgents.declarativeAgents[0].file": {"copilotAgents", "declarativeAgents", 0, "file"},
		"$['@odata.type']": {"@odata.type"}, `$['it\'s']`: {"it's"}, `$['a\\b']`: {`a\b`}, "$.allowed-tools": {"allowed-tools"},
	} {
		if got := jsonPath(path); got != want {
			t.Errorf("%v is %s, want %s", path, got, want)
		}
	}
}

func TestAReportNotesEachLevelInOrder(t *testing.T) {
	noted := &report{}
	file := noted.file("manifest.json")
	file.fail(value.Path{"version"}, "app-version", "starts with 0")
	file.warn(nil, "package-layout", "extra files")
	file.info(value.Path{"capabilities"}, "agent-licence", "a user needs: none")
	want := []Finding{
		{Fail, "manifest.json", "$.version", "app-version", "starts with 0"},
		{Warn, "manifest.json", "", "package-layout", "extra files"},
		{Info, "manifest.json", "$.capabilities", "agent-licence", "a user needs: none"},
	}
	if !reflect.DeepEqual(noted.findings, want) {
		t.Errorf("noted %+v", noted.findings)
	}
	if !Failed(noted.findings) || Failed(noted.findings[1:]) {
		t.Error("only a FAIL is a failure")
	}
}
