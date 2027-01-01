// Package sharedcases holds the cases the Python ldo, LibreDevOpsHelpers (the PowerShell
// module) and ldo-go must all meet: each file is a contract, and a copy of the Python
// repository's tests/fakes/shared. The tests here run every case, so the three read,
// repair, check, get, merge and write alike. Change a case in the Python repository
// first, then copy the folder here. Each file's "about" says what its cases hold.
//
//   - merge.json: core/jsonmerge
//   - json.json: core/jsontext
//   - paths.json: core/fieldpaths
//   - yaml-write.json: core/yamltext
//   - yaml-read.json: core/yamlreader
//   - yaml-check.json: core/yamlcheck
//   - json-schema.json: core/jsonschema, with core/yamlcheck and core/jsontext's Check
//   - json-patch.json: core/jsonpatch
//   - keychain.json: core/keychain
//   - secret-command.json: core/secretcommand, core/config and core/configpath
//   - wdl-expressions.json: microsoft/logicapps' expression reader
//   - detection-continuous.json, detection-action-types.json and
//     detection-exclusions.json: microsoft/detections
//   - policy-eval.json: microsoft/policy's evaluation
//   - pivot.json: microsoft/xdr's pivot (recorded in part in the Python repository, and
//     never here)
//   - incident-changes.json: microsoft/incidents' changes
//   - tfpolicy-read.json and tfpolicy-lint.json: terraform's reader, and terraform/policy's
//     Lint
//   - terraform-coverage.json: terraform/coverage (its cases are what the script the modules
//     carried finds)
package sharedcases

import (
	"embed"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

//go:embed *.json
var files embed.FS

// File is the whole of <name>.json, its keys in order and its numbers as written (a
// json.Number each: value.Normal makes whole numbers and floats of them).
func File(t testing.TB, name string) yamltext.Ordered {
	t.Helper()
	data, err := files.ReadFile(name + ".json")
	if err != nil {
		t.Fatalf("no shared cases named %s: %v", name, err)
	}
	decoded, err := yamltext.Decode(data, true)
	if err != nil {
		t.Fatalf("%s.json is not JSON: %v", name, err)
	}
	file, ok := decoded.(yamltext.Ordered)
	if !ok {
		t.Fatalf("%s.json is not an object", name)
	}
	return file
}

// Cases is the cases in <name>.json, each with its keys in order.
func Cases(t testing.TB, name string) []yamltext.Ordered {
	t.Helper()
	listed, _ := File(t, name).Get("cases")
	items, _ := listed.([]any)
	cases := make([]yamltext.Ordered, 0, len(items))
	for _, item := range items {
		if found, ok := item.(yamltext.Ordered); ok {
			cases = append(cases, found)
		}
	}
	if len(cases) == 0 {
		t.Fatalf("%s.json has no cases", name)
	}
	return cases
}

// Name is a case's name, for t.Run.
func Name(found yamltext.Ordered) string {
	return Text(found, "name")
}

// Text is the text a case holds under key, and "" when it holds none.
func Text(found yamltext.Ordered, key string) string {
	held, _ := found.Get(key)
	text, _ := held.(string)
	return text
}

// Shape is a value as the cases compare it: key order kept, numbers by value, and true
// never 1, so two values have the same shape only when JSON would call them the same.
func Shape(found any) string {
	var text strings.Builder
	shape(&text, value.Normal(found), false)
	return text.String()
}

// TypedShape is a value as the YAML reading cases compare it: as Shape, but a whole
// number is never a float, since YAML types 10 and 10.0 apart.
func TypedShape(found any) string {
	var text strings.Builder
	shape(&text, value.Normal(found), true)
	return text.String()
}

func shape(text *strings.Builder, found any, typed bool) {
	switch v := found.(type) {
	case nil:
		text.WriteString("null")
	case bool:
		text.WriteString("bool:" + strconv.FormatBool(v))
	case string:
		text.WriteString("text:" + strconv.Quote(v))
	case []any:
		text.WriteString("[")
		for _, item := range v {
			shape(text, item, typed)
			text.WriteString(",")
		}
		text.WriteString("]")
	case yamltext.Ordered:
		text.WriteString("{")
		for _, pair := range v {
			text.WriteString(strconv.Quote(pair.Key) + "=")
			shape(text, pair.Value, typed)
			text.WriteString(",")
		}
		text.WriteString("}")
	case json.Number:
		if typed {
			text.WriteString("whole:" + v.String())
			return
		}
		number, _ := value.Float(v)
		text.WriteString("number:" + floatText(number))
	case float64:
		if typed {
			text.WriteString("float:" + floatText(v))
			return
		}
		text.WriteString("number:" + floatText(v))
	default:
		text.WriteString("other")
	}
}

func floatText(number float64) string {
	if math.IsNaN(number) {
		return "nan"
	}
	return strconv.FormatFloat(number, 'g', -1, 64)
}
