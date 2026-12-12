package yamlreader

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
)

// testdata/patterns.json is what the Python reader's own regular expressions match, at
// every position of every text of up to three characters of the kinds the plain text
// patterns tell apart, of every character YAML gives a meaning before and after each
// kind of neighbour, and of longer random texts. The scanners here stand for those
// patterns (Go's regexp has no lookahead or lookbehind), so they must match the same.

type patternCases struct {
	Plain [][]string `json:"plain"`
	Every [][]string `json:"every"`
}

func TestTheScannersMatchWhatThePythonsPatternsMatch(t *testing.T) {
	data, err := os.ReadFile("testdata/patterns.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases patternCases
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Plain) < 1500 || len(cases.Every) < 250 {
		t.Fatalf("%d and %d cases: the file is not whole", len(cases.Plain), len(cases.Every))
	}
	for _, found := range append(cases.Plain, cases.Every...) {
		reading := &reader{text: []rune(found[0])}
		ends := []struct {
			pattern string
			end     func(at int) int
		}{
			{"_PLAIN_BLOCK", func(at int) int { return reading.plainEnd(at, false) }},
			{"_PLAIN_FLOW", func(at int) int { return reading.plainEnd(at, true) }},
			{"_PLAIN_START_BLOCK", func(at int) int { return at + matched(reading.plainStart(at, false)) }},
			{"_PLAIN_START_FLOW", func(at int) int { return at + matched(reading.plainStart(at, true)) }},
			{"_SPACES", reading.spacesEnd},
			{"_NAME", reading.nameEnd},
			{"_TAG", reading.tagEnd},
			{"_DIRECTIVE_NAME", reading.directiveNameEnd},
			{"_DOUBLE_RUN", reading.doubleRunEnd},
			{"_SINGLE_RUN", reading.singleRunEnd},
		}
		for index, wanted := range found[1:] {
			if len(wanted) != len(reading.text)+1 {
				t.Fatalf("%q: %s has %d positions, the text %d", found[0], ends[index].pattern, len(wanted), len(reading.text)+1)
			}
			for at, digit := range wanted {
				length, _ := strconv.ParseInt(string(digit), 36, 0)
				if got := ends[index].end(at) - at; got != int(length) {
					t.Errorf("%s at %d of %q takes %d characters, the Python's %d", ends[index].pattern, at, found[0], got, length)
				}
			}
		}
	}
}

// matched is 1 for a pattern that matched and 0 for one that did not.
func matched(found bool) int {
	if found {
		return 1
	}
	return 0
}
