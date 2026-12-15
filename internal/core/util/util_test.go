package util

import (
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

func TestGUIDsAreCheckedAndLowered(t *testing.T) {
	got, err := RequireGUID(" 7C917DB0-71F2-438E-9554-388FFCAB8764 ", "a tenant id")
	if err != nil || got != "7c917db0-71f2-438e-9554-388ffcab8764" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := RequireGUID("7c917db0\n", "a tenant id"); !errs.Is(err, errs.Input) {
		t.Fatalf("a bad id passed: %v", err)
	}
}

func TestHostNamesAreSafeForAQuery(t *testing.T) {
	if got, err := RequireHost(" web01.corp.example. "); err != nil || got != "web01.corp.example" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"web01' or 1=1", "web 01", "web\n01", ""} {
		if _, err := RequireHost(bad); err == nil {
			t.Fatalf("%q passed", bad)
		}
	}
	if names := CandidateNames("web01.corp.example"); len(names) != 2 || names[1] != "web01" {
		t.Fatalf("candidates %v", names)
	}
	if names := CandidateNames("WEB01"); len(names) != 1 {
		t.Fatalf("candidates %v", names)
	}
}

func TestNamesSplitOnCommasAndSpacesWithoutRepeats(t *testing.T) {
	got := SplitNames([]string{"a,b", "c  d", "A", ""})
	if len(got) != 4 || got[0] != "a" || got[3] != "d" {
		t.Fatalf("got %v", got)
	}
}

func TestODataLiterals(t *testing.T) {
	if ODataString("O'Brien") != "'O''Brien'" {
		t.Fatal(ODataString("O'Brien"))
	}
	when := time.Date(2026, 9, 24, 11, 11, 12, 5, time.FixedZone("BST", 3600))
	if ODataDatetime(when) != "2026-09-24T10:11:12Z" {
		t.Fatal(ODataDatetime(when))
	}
}

func TestDatetimesFromAPIs(t *testing.T) {
	cases := map[string]string{
		"2026-09-24T10:11:12Z":         "2026-09-24T10:11:12Z",
		"2026-09-24T10:11:12.1234567Z": "2026-09-24T10:11:12.1234567Z",
		"2026-09-24T11:11:12+01:00":    "2026-09-24T10:11:12Z",
		"2026-09-24T10:11:12":          "2026-09-24T10:11:12Z",
		"2026-09-24":                   "2026-09-24T00:00:00Z",
	}
	for in, want := range cases {
		if got := ParseDatetime(in).Format(time.RFC3339Nano); got != want {
			t.Fatalf("%s: got %s, want %s", in, got, want)
		}
	}
	for _, unknown := range []any{"0001-01-01T00:00:00Z", "1601-01-01T00:00:00Z", "", "soon", 3.0, nil} {
		if !ParseDatetime(unknown).IsZero() {
			t.Fatalf("%v read as a time", unknown)
		}
	}
}

func TestDurations(t *testing.T) {
	for in, want := range map[string]time.Duration{"90": 90 * time.Second, "15m": 15 * time.Minute,
		"1h30m": 90 * time.Minute, "7d": 7 * 24 * time.Hour, "2 h": 2 * time.Hour} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Fatalf("%s: got %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"0", "0s", "7x", "h", "1h tomorrow"} {
		if _, err := ParseDuration(bad); !errs.Is(err, errs.Input) {
			t.Fatalf("%q passed", bad)
		}
	}
	if FormatSpan(7*24*time.Hour) != "7d" || FormatSpan(36*time.Hour) != "36h" || FormatSpan(90*time.Second) != "1m 30s" {
		t.Fatal(FormatSpan(36 * time.Hour))
	}
	for span, want := range map[time.Duration]string{45 * time.Second: "45s", 725 * time.Second: "12m 05s",
		3*time.Hour + 7*time.Minute: "3h 07m", 52 * time.Hour: "2d 04h", -45 * time.Second: "45s"} {
		if got := FormatDuration(span); got != want {
			t.Fatalf("%v: got %s", span, got)
		}
	}
}

func TestGrouped(t *testing.T) {
	for value, want := range map[float64]string{1234.5: "1,234.50", 999: "999.00", -1234567.891: "-1,234,567.89", 0.0004: "0.00"} {
		if got := Grouped(value, 2); got != want {
			t.Errorf("%v: %s", value, got)
		}
	}
	if Grouped(1234.5678, 3) != "1,234.568" || Grouped(12345, 0) != "12,345" {
		t.Error(Grouped(12345, 0))
	}
}

// The cases and their answers are Python's own repr, run on each.
// White space is what Python's str.strip takes off: the information separators too, which
// Go's own TrimSpace keeps, and not the zero-width space, which neither takes.
func TestPythonStripTrimsWhatPythonTrims(t *testing.T) {
	for _, space := range []rune{'\t', '\n', '\v', '\f', '\r', ' ', 0x1c, 0x1d, 0x1e, 0x1f, 0x85, 0xa0, 0x1680, 0x2000, 0x200a,
		0x2028, 0x2029, 0x202f, 0x205f, 0x3000} {
		if !PythonSpace(space) {
			t.Errorf("U+%04X is white space to Python", space)
		}
		if got := PythonStrip(string(space) + "a b" + string(space)); got != "a b" {
			t.Errorf("U+%04X: %q", space, got)
		}
	}
	for _, other := range []rune{'a', '_', 0x00, 0x08, 0x0e, 0x1b, 0x21, 0x84, 0x86, 0x180e, 0x200b, 0x2060, 0xfeff} {
		if PythonSpace(other) {
			t.Errorf("U+%04X is not white space to Python", other)
		}
	}
	if got := PythonStrip("\x1f"); got != "" {
		t.Errorf("an information separator alone is nothing, not %q", got)
	}
	if got := PythonStrip(" a\u200b "); got != "a\u200b" {
		t.Errorf("a zero-width space is kept: %q", got)
	}
}

func TestPythonReprQuotesAsPythonDoes(t *testing.T) {
	for _, test := range []struct{ value, want string }{
		{"PT5M", "'PT5M'"},
		{"Malware", "'Malware'"},
		{"it's", "\"it's\""},
		{"say \"hi\"", "'say \"hi\"'"},
		{"both ' and \"", "'both \\' and \"'"},
		{"back\\slash", "'back\\\\slash'"},
		{"line\nbreak\ttab\rret", "'line\\nbreak\\ttab\\rret'"},
		{"nul\u0000del\u007fbell\u0007", "'nul\\x00del\\x7fbell\\x07'"},
		{"caf\u00e9", "'caf\u00e9'"},
		{"", "''"},
		{"x\nquery: evil", "'x\\nquery: evil'"},
		{"a\u00a0b", "'a\\xa0b'"},
		{"zero\u200bwidth", "'zero\\u200bwidth'"},
		{"tag\U000e0001", "'tag\\U000e0001'"},
		{"priv\ue000", "'priv\\ue000'"},
		{"line\u2028sep\u0085\u00ad\ufeff", "'line\\u2028sep\\x85\\xad\\ufeff'"},
		{"snow\u2603 \U0001f600", "'snow\u2603 \U0001f600'"},
	} {
		if got := PythonRepr(test.value); got != test.want {
			t.Errorf("%q: %s, want %s", test.value, got, test.want)
		}
	}
}

func TestTheNameMeantIsTheNearest(t *testing.T) {
	names := []string{"status", "severity", "Query", "tags"}
	for word, want := range map[string]string{"statuss": "status", "QUERY": "Query", "sevrity": "severity", "tag": "tags"} {
		if got, ok := Closest(word, names); !ok || got != want {
			t.Errorf("%s: %q, want %s", word, got, want)
		}
	}
	// Too far from any of them, and nothing to choose from.
	for _, word := range []string{"zzzzzz", "x"} {
		if got, ok := Closest(word, names); ok {
			t.Errorf("%s: %q", word, got)
		}
	}
	if _, ok := Closest("status", nil); ok {
		t.Error("no names")
	}
	// The first of the nearest: both are one letter away.
	if got, _ := Closest("ab", []string{"ax", "ay"}); got != "ax" {
		t.Error(got)
	}
	// A short word is allowed one letter, counted in characters and not bytes.
	if got, ok := Closest("éè", []string{"éé"}); !ok || got != "éé" {
		t.Error(got)
	}
}

func TestOnlyASCIIIsLowered(t *testing.T) {
	if got := ASCIILower("AZazÉİ 09_"); got != "azazÉİ 09_" {
		t.Error(got)
	}
}

func TestEditDistanceCountsLetters(t *testing.T) {
	for _, test := range []struct {
		first, second string
		want          int
	}{
		{"", "", 0}, {"abc", "", 3}, {"", "abc", 3}, {"kitten", "sitting", 3}, {"flaw", "lawn", 2},
		{"same", "same", 0}, {"café", "cafe", 1},
	} {
		if got := EditDistance(test.first, test.second); got != test.want {
			t.Errorf("%s to %s: %d, want %d", test.first, test.second, got, test.want)
		}
	}
}
