package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
)

// The error a command ends with, and its hint, are coloured by where they go alone. The
// Python ldo was tried on a pseudo-terminal and with pipes, with NO_COLOR, FORCE_COLOR,
// --colour and --no-colour: it colours the two lines on a terminal whatever those say, and
// never anywhere else, while its notes and warnings follow them.

func TestTheLastErrorIsPlainOffATerminalWhateverWasAsked(t *testing.T) {
	folder := t.TempDir()
	rules, tests := kustofake.WriteSuite(t, folder, kustofake.Rule, kustofake.Tests)
	excluded := documentFile(t, folder, "exclusions.yaml", excludedHosts)
	h := newHarness(t, kustofake.New(nil).Handler)
	missing := filepath.Join(folder, "nowhere")
	want := "error: " + missing + " does not exist\nhint: name rule files or a folder of them\n"
	if got := h.fails(ExitError, "--colour", "xdr", "detections", "check", missing); got != want {
		t.Errorf("%q", got)
	}
	// The note before it is in colour, as asked: only the last words are not.
	got := h.fails(ExitError, append([]string{"--colour"}, testArgs(rules, tests, "--exclusions", excluded, "--engine", "https://kusto.example.com")...)...)
	want = colour.Style("1 exclusion(s) in force, applied to 1 rule(s)", "bright_black", false, false) + "\n" +
		"error: https://kusto.example.com is not on this machine: the tests run only in a Kusto emulator here\n" +
		"hint: start the Kusto emulator on this machine, which accepts Microsoft's licence for it: " +
		"docker run -d -e ACCEPT_EULA=Y -p 8080:8080 mcr.microsoft.com/azuredataexplorer/kustainer-linux:latest\n"
	if got != want {
		t.Errorf("%q", got)
	}
}

// terminal is a pseudo-terminal, for what asks whether a file is one: the test is skipped
// where there is none to open.
func terminal(t *testing.T) *os.File {
	t.Helper()
	file, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if !colour.IsTerminal(file) {
		t.Skip("/dev/ptmx is no terminal here")
	}
	return file
}

func TestTheLastErrorIsColouredOnATerminalWhateverWasAsked(t *testing.T) {
	stderr := terminal(t)
	h := newHarness(t, nil)
	for _, args := range [][]string{{"welcome"}, {"--no-colour", "welcome"}, {"--colour", "welcome"}} {
		h.run(args...)
		h.err.Reset()
		h.rt.Console.ErrFile = stderr
		code := exitCode(h.rt, NewRoot(h.rt), args, errs.Inputf("nowhere does not exist").WithHint("name rule files or a folder of them"))
		want := "\x1b[31merror: nowhere does not exist\x1b[0m\n\x1b[33mhint: name rule files or a folder of them\x1b[0m\n"
		if got := h.err.String(); code != ExitError || got != want {
			t.Errorf("%v: exit %d, %q", args, code, got)
		}
	}
	// With no hint there is one line, and colour codes of the message's own are kept.
	h.err.Reset()
	lastWords(h.rt, "no such file: \x1b[1mx\x1b[0m", "")
	if got := h.err.String(); got != "\x1b[31merror: no such file: \x1b[1mx\x1b[0m\x1b[0m\n" {
		t.Errorf("%q", got)
	}
}

// Off a terminal a message's own colour codes are dropped, as click drops them for the
// Python; and a structured log takes the error as a record, the hint with it.
func TestTheLastErrorOffATerminalHoldsNoCodesAndALogTakesARecord(t *testing.T) {
	h := newHarness(t, nil)
	h.run("welcome")
	h.err.Reset()
	lastWords(h.rt, "no such file: \x1b[1mx\x1b[0m", "name \x1b[31mone\x1b[0m")
	if got := h.err.String(); got != "error: no such file: x\nhint: name one\n" {
		t.Errorf("%q", got)
	}
	stderr := h.fails(ExitError, "--log-format", "json", "xdr", "detections", "check", filepath.Join(t.TempDir(), "nowhere"))
	contains(t, stderr, `"level":"error"`, `"hint":"name rule files or a folder of them"`, `"logger":"`+brand.Command+`"`)
}

// finding is a harness in a folder with one finding, for a command whose exit code is 3 when
// what it found can be written.
func finding(t *testing.T) *harness {
	t.Helper()
	h := policyHarness(t)
	change(t, policyFile, terraformfake.Policy{Name: "Wrong"}.Text())
	h.policy(3, "lint")
	h.out.Reset()
	h.err.Reset()
	return h
}

// A file that is open for reading alone refuses what is written to it, as a full disk does.
func TestOutputThatCannotBeWrittenIsAnErrorWhateverWasFound(t *testing.T) {
	h := finding(t)
	refuses, err := os.Open(policyFile)
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = refuses
	defer func() {
		os.Stdout = stdout
		_ = refuses.Close()
	}()
	for _, args := range [][]string{{"-o", "table"}, {"-o", "json"}, {"-o", "csv"}, {"-o", "tsv"}, {"-o", "html"}, {"--help"}} {
		h.err.Reset()
		h.rt.Console = render.Stdio()
		h.rt.Console.Err, h.rt.Console.ErrFile = h.err, nil
		code, _ := execute(h.rt, append([]string{"terraform", "policy", "lint"}, args...))
		said := h.err.String()
		if code != ExitError || !strings.Contains(said, "error: cannot write the output: ") || strings.Count(said, "error: ") != 1 {
			t.Errorf("%v: exit %d, %s", args, code, said)
		}
	}
}

func TestAPageThatCannotBeWrittenIsAnErrorWhateverWasFound(t *testing.T) {
	h := finding(t)
	console := terminal(t)
	h.rt.Console = &render.Console{Out: h.out, Err: h.err, OutFile: console, ErrFile: console, Now: h.rt.Now}
	t.Setenv("PATH", "") // with no browser on it to open the page, were it written
	page, err := filepath.Abs(brand.Command + "-terraform-policy-lint-20260924-120000.html")
	if err == nil {
		err = os.Mkdir(page, 0o700) // where the page would go
	}
	if err != nil {
		t.Fatal(err)
	}
	// The run goes by what it was told about colour until it is over.
	code, _ := execute(h.rt, []string{"--no-colour", "terraform", "policy", "lint", "-o", "html"})
	if want := "\nerror: cannot write " + page + ": "; code != ExitError || !strings.Contains(h.err.String(), want) {
		t.Errorf("exit %d, %q", code, h.err)
	}
}
