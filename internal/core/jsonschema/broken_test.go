package jsonschema

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// Valid or not, as jsonschema says ---------------------------------------------------------
//
// The Python's tests hold core.json_schema to the jsonschema package for thousands of
// documents made by breaking a valid one. jsonschema cannot run here, so
// testdata/broken.py wrote the very documents those tests make into
// testdata/broken.json.gz.b64, each with jsonschema's answer and with what the Python ldo
// found in it. (The file is gzipped, and in base64 to be text.)

type brokenSet struct {
	Name      string           `json:"name"`
	Schema    string           `json:"schema"`
	Documents []brokenDocument `json:"documents"`
}

// brokenDocument is a document's JSON text, whether jsonschema finds it valid, and the
// problems the Python ldo finds in it.
type brokenDocument struct {
	text     string
	valid    bool
	problems any
}

func (d *brokenDocument) UnmarshalJSON(data []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	if err := json.Unmarshal(parts[0], &d.text); err != nil {
		return err
	}
	if err := json.Unmarshal(parts[1], &d.valid); err != nil {
		return err
	}
	return json.Unmarshal(parts[2], &d.problems)
}

func brokenSets(t *testing.T) map[string]brokenSet {
	t.Helper()
	file, err := os.Open("testdata/broken.json.gz.b64")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unpacked, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, file))
	if err != nil {
		t.Fatal(err)
	}
	var sets []brokenSet
	if err := json.NewDecoder(unpacked).Decode(&sets); err != nil {
		t.Fatal(err)
	}
	found := map[string]brokenSet{}
	for _, set := range sets {
		found[set.Name] = set
	}
	return found
}

// differ is the documents of a set that this package passes and jsonschema does not, or
// the other way about, and how many of the set jsonschema finds invalid. What this
// package finds in each must be what the Python ldo found, too.
func differ(t *testing.T, set brokenSet) (differ []string, invalid int) {
	t.Helper()
	schema, err := FromText(set.Schema, "test.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range set.Documents {
		parsed, err := jsontext.Parse(item.text, false)
		if err != nil || len(parsed.Documents) != 1 {
			t.Fatalf("the document %s is not read: %v", item.text, err)
		}
		problems := schema.Check(parsed.Documents[0])
		passes := true
		for _, problem := range problems {
			if problem.Severity == "error" {
				passes = false
			}
		}
		if !item.valid {
			invalid++
		}
		if passes != item.valid {
			differ = append(differ, item.text)
		}
		if ours, theirs := written(t, problems), compact(t, item.problems); ours != theirs {
			t.Errorf("the document %s gives\n  %s\nnot\n  %s", item.text, ours, theirs)
		}
	}
	return differ, invalid
}

func TestBrokenRulesAreValidOrNotAsJsonschemaSays(t *testing.T) {
	set := brokenSets(t)["rules"]
	if len(set.Documents) != 3000 {
		t.Fatalf("%d documents, where the Python's test breaks 3000", len(set.Documents))
	}
	differ, invalid := differ(t, set)
	if len(differ) != 0 {
		t.Errorf("%d documents are valid here and not to jsonschema, or the other way about: %s", len(differ), differ[0])
	}
	if invalid <= 1000 || invalid >= 2900 { // enough of each for the test to bite
		t.Errorf("%d of the documents are invalid", invalid)
	}
}

func TestBrokenModuleRulesAreValidOrNotAsJsonschemaSays(t *testing.T) {
	set := brokenSets(t)["module rules"]
	if len(set.Documents) != 2000 {
		t.Fatalf("%d documents, where the Python's test breaks 2000", len(set.Documents))
	}
	differ, invalid := differ(t, set)
	if len(differ) != 0 {
		t.Errorf("%d documents are valid here and not to jsonschema, or the other way about: %s", len(differ), differ[0])
	}
	if invalid <= 1000 || invalid >= 1950 {
		t.Errorf("%d of the documents are invalid", invalid)
	}
}

// Microsoft's declarative agent schema says draft 4 and uses const and propertyNames; read
// as draft 7, both checkers agree on a broken agent. It is what Microsoft publishes, with
// patterns that look ahead and behind.
func TestBrokenDeclarativeAgentsAreValidOrNotAsJsonschemaSays(t *testing.T) {
	set := brokenSets(t)["declarative agents"]
	if len(set.Documents) != 1500 {
		t.Fatalf("%d documents, where the Python's test breaks 1500", len(set.Documents))
	}
	differ, invalid := differ(t, set)
	if len(differ) != 0 {
		t.Errorf("%d documents are valid here and not to jsonschema, or the other way about: %s", len(differ), differ[0])
	}
	if invalid <= 500 || invalid >= 1490 {
		t.Errorf("%d of the documents are invalid", invalid)
	}
}
