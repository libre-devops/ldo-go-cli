package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
)

// A page from each program was compared byte for byte: the Python's html.escape writes a
// double quote as &quot; and a single one as &#x27;, and so does this.
func TestThePageWritesEntitiesAsThePythonDoes(t *testing.T) {
	report := &render.Report{
		Command: brand.Command + ` json get "it's" a<b`,
		Heading: "json get",
		Notes:   [][2]string{{"note", brand.Suggest("json show --repair") + " fixes 1 & more"}},
		Tables: []render.ReportTable{{Headers: []string{`A "B"`},
			Rows: [][]render.Cell{{render.Plain(`the key "name" isn't <b>`)}, {render.Coloured(`"x" & 'y'`, "red")}}}},
	}
	page := HTMLPage(report, time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC))
	contains(t, page,
		"<code>"+brand.Command+" json get &quot;it&#x27;s&quot; a&lt;b</code>",
		`<p class="note">&#x27;`+brand.Command+` json show --repair&#x27; fixes 1 &amp; more</p>`,
		"<th>A &quot;B&quot;</th>",
		"<td>the key &quot;name&quot; isn&#x27;t &lt;b&gt;</td>",
		`<span class="pill err">&quot;x&quot; &amp; &#x27;y&#x27;</span>`,
		"<footer>Written 2026-09-24 12:00 UTC by ")
	for _, other := range []string{"&#34;", "&#39;"} {
		if strings.Contains(page, other) {
			t.Errorf("the page holds %s", other)
		}
	}
}

// Each is as Python's shlex.join writes it.
func TestTheCommandLineOnAPageCanBeGivenToAShellAgain(t *testing.T) {
	for arg, want := range map[string]string{
		"a-b_c.d/e:f,g=h+i@j%K9": "a-b_c.d/e:f,g=h+i@j%K9",
		"":                       "''",
		"two words":              "'two words'",
		"a\n":                    "'a\n'",
		"it's":                   `'it'"'"'s'`,
		"r\u00e8gles":            "'r\u00e8gles'",
		"caf\xe9":                "'caf\xe9'",
		"{a}":                    "'{a}'",
		"~":                      "'~'",
		"a!b^c":                  "'a!b^c'",
	} {
		if got := shellJoin([]string{brand.Command, arg, "x"}); got != brand.Command+" "+want+" x" {
			t.Errorf("%q: %s", arg, got)
		}
	}
}

// The page says when it was written in UTC, as the Python's does, whatever zone the clock
// is in: it is made to be passed on.
func TestThePageSaysWhenItWasWrittenInUTC(t *testing.T) {
	h := newHarness(t, nil)
	h.rt.Now = func() time.Time { return testNow.In(time.FixedZone("EST", -5*3600)) }
	page := h.ok("profiles", "-o", "html")
	contains(t, page, "<footer>Written 2026-09-24 12:00 UTC by ")
	if strings.Contains(page, "EST") {
		t.Error("the page's time is in the clock's zone")
	}
}

// /dev/null is a device, as a terminal is, and is no terminal: a page sent there is
// written to it, as the Python writes it, and not to a file for a browser to open.
func TestAPageSentToADeviceThatIsNoTerminalIsWrittenToIt(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = null.Close() }()
	here := t.TempDir()
	t.Chdir(here)
	h := newHarness(t, nil)
	h.run("welcome")
	h.out.Reset()
	h.err.Reset()
	h.rt.Console.OutFile = null
	report := &render.Report{Heading: "profiles", Tables: []render.ReportTable{{Headers: []string{"PROFILE"},
		Rows: [][]render.Cell{{render.Plain("dev")}}}}}
	if err := writeHTML(h.rt, report); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h.out.String(), "<!doctype html>") || h.err.Len() != 0 {
		t.Errorf("stdout %.40q, stderr %q", h.out, h.err)
	}
	if written, _ := os.ReadDir(here); len(written) != 0 {
		t.Errorf("a file was written: %v", written)
	}
}
