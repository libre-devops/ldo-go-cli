package terraformfake

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// PolicyModule is the made-up module the policies are about.
const PolicyModule = "example.test/storage"

// Nonsense is what validate refuses, as the real one does an attribute no provider has.
const Nonsense = "meta.nonsense"

// Policy is a policy on the module. What is left out is that of a policy which has the module
// pinned to a version.
type Policy struct {
	Name      string
	Condition string
	Filter    string
	Message   string
	// NoEnforce leaves the enforce block out.
	NoEnforce bool
}

// Text is the policy as its file has it: its condition at line 5, or at line 6 after a filter
// at line 3.
func (p Policy) Text() string {
	lines := []string{fmt.Sprintf("module_policy %q %q {", PolicyModule, or(p.Name, "pinned")), `  enforcement_level = "advisory"`}
	if p.Filter != "" {
		lines = append(lines, "  filter            = "+p.Filter)
	}
	if !p.NoEnforce {
		lines = append(lines, "", "  enforce {", "    condition     = "+or(p.Condition, "meta.version != null"),
			"    error_message = "+or(p.Message, `"Give the module a version."`), "  }")
	}
	return strings.Join(append(lines, "}", ""), "\n")
}

// Mock is a module as the tests make it up: its Version as written, a Setting, such as
// expect_failure = true, and its Module when it is not the one the policies are about.
type Mock struct {
	Name    string
	Version string
	Setting string
	Module  string
}

func (m Mock) text() string {
	lines := []string{fmt.Sprintf("module %q %q {", or(m.Module, PolicyModule), m.Name)}
	if m.Setting != "" {
		lines = append(lines, "  "+m.Setting)
	}
	return strings.Join(append(lines, "  meta = { version = "+m.Version+" }", "}", ""), "\n")
}

// Mocks that prove the policy when a file has both.
var (
	Versioned   = Mock{Name: "versioned", Version: `"5.2.0"`}
	Unversioned = Mock{Name: "unversioned", Version: "null", Setting: "expect_failure = true"}
)

// Tests is a test file of mocks for the policies in modules.policy.hcl.
func Tests(mocks ...Mock) string { return TestsOf(`"modules.policy.hcl"`, mocks...) }

// TestsOf is a test file of mocks for targets, as written.
func TestsOf(targets string, mocks ...Mock) string {
	parts := []string{"policytest {\n  targets = [" + targets + "]\n}\n"}
	for _, mock := range mocks {
		parts = append(parts, mock.text())
	}
	return strings.Join(parts, "\n")
}

func or(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}

// WritePolicies writes files by their paths below folder: when there are none, a policy whose
// tests prove it, in policies/ and tests/. It gives the folder.
func WritePolicies(t testing.TB, folder string, files map[string]string) string {
	t.Helper()
	if files == nil {
		files = map[string]string{
			"policies/modules.policy.hcl":  Policy{}.Text(),
			"tests/modules.policytest.hcl": Tests(Versioned, Unversioned),
		}
	}
	return write(t, folder, files)
}

// judge is tfpolicy: it exits 0 when the policies are valid, or every mock is judged as it
// expects, else 1. What came of it goes to stdout, a test's on the line after its name, and
// what is wrong to stderr, all of it in colour.
func judge(args []string) (process.Result, error) {
	options := map[string]string{}
	for _, arg := range args[1:] {
		name, value, _ := strings.Cut(arg, "=")
		options[name] = value
	}
	policies, err := files(options["--policies"], ".policy.hcl")
	if err != nil {
		return process.Result{}, err
	}
	var results, wrong []string
	if args[0] == "validate" {
		for _, file := range policies {
			if strings.Contains(file.text, Nonsense) {
				wrong = append(wrong, file.name+" is not valid")
			}
		}
		result := "Success!"
		if len(wrong) > 0 {
			result = "Failure!"
		}
		return said([]string{result}, wrong), nil
	}
	judges := []block{}
	for _, file := range policies {
		judges = append(judges, blocks(file.text, "module_policy")...)
	}
	tests, err := files(options["--tests"], ".policytest.hcl")
	if err != nil {
		return process.Result{}, err
	}
	for _, file := range tests {
		results = append(results, " # "+file.name+"... running")
		before := len(wrong)
		for _, mock := range blocks(file.text, "module") {
			passed := asExpected(mock, judges)
			if !passed {
				wrong = append(wrong, mock.name+" is not as expected")
			}
			results = append(results, "   # module."+mock.module+"...", word(passed))
		}
		results = append(results, " # "+file.name+"... "+word(len(wrong) == before))
	}
	return said(results, wrong), nil
}

func word(passed bool) string {
	if passed {
		return "\x1b[32mpass\x1b[0m"
	}
	return "\x1b[31mfail\x1b[0m"
}

func said(results, wrong []string) process.Result {
	result := process.Result{Stdout: strings.Join(results, "\n") + "\n"}
	for _, line := range wrong {
		result.Stderr += "\x1b[31mError: " + line + "\x1b[0m\n"
		result.ExitCode = 1
	}
	return result
}

type file struct{ name, text string }

// files are those in folder with an ending, without a byte order mark or carriage returns.
func files(folder, ending string) ([]file, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var found []file
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ending) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil {
			return nil, err
		}
		text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
		found = append(found, file{entry.Name(), strings.ReplaceAll(text, "\r\n", "\n")})
	}
	return found, nil
}

// block is a policy or a mock: its labels, and the values it gives each name, without their
// comments.
type block struct {
	module, name string
	values       map[string][]string
}

var (
	head      = regexp.MustCompile(`^(\w+) "([^"]*)" "([^"]*)" \{`)
	attribute = regexp.MustCompile(`^\s+(\w+)\s*= (.*)$`)
	comments  = regexp.MustCompile(`/\*.*?\*/|(#|//).*$`)
)

// blocks are those of one kind in a file laid out as Policy and Mock write them: a block opens
// and closes at the start of a line, and an attribute is a line.
func blocks(text, kind string) []block {
	var found []block
	open := false
	for _, line := range strings.Split(text, "\n") {
		if opened := head.FindStringSubmatch(line); opened != nil {
			if open = opened[1] == kind; open {
				found = append(found, block{module: opened[2], name: opened[3], values: map[string][]string{}})
			}
		} else if given := attribute.FindStringSubmatch(line); given != nil && open {
			values := found[len(found)-1].values
			values[given[1]] = append(values[given[1]], strings.TrimSpace(comments.ReplaceAllString(given[2], "")))
		}
	}
	return found
}

var (
	held  = regexp.MustCompile(`(\w+)\s*=\s*("[^"]*"|\w+)`)
	reads = regexp.MustCompile(`\$\{meta\.(\w+)`)
)

// asExpected reports whether a mock is judged as it says. When a policy fails it with a
// message that reads what the mock leaves out, that is an error of its own, whatever the mock
// expects.
func asExpected(mock block, judges []block) bool {
	meta := map[string]string{}
	for _, pair := range held.FindAllStringSubmatch(strings.Join(mock.values["meta"], " "), -1) {
		meta[pair[1]] = pair[2]
	}
	failed := false
	for _, judge := range judges {
		if judge.module != mock.module || !breaks(meta, judge) {
			continue
		}
		failed = true
		for _, read := range reads.FindAllStringSubmatch(strings.Join(judge.values["error_message"], " "), -1) {
			if _, has := meta[read[1]]; !has {
				return false
			}
		}
	}
	return failed == slices.Contains(mock.values["expect_failure"], "true")
}

// breaks reports whether a policy fails what a mock holds: one of its conditions does not
// hold, and its filters, if it has any, do.
func breaks(meta map[string]string, judge block) bool {
	fails := func(expression string) bool { return !holds(expression, meta) }
	return !slices.ContainsFunc(judge.values["filter"], fails) && slices.ContainsFunc(judge.values["condition"], fails)
}

func holds(expression string, meta map[string]string) bool {
	expression = strings.Trim(expression, "( )")
	if expression == "true" || expression == "false" {
		return expression == "true"
	}
	parts := strings.SplitN(strings.TrimPrefix(expression, "meta."), " ", 3)
	return (or(meta[parts[0]], "null") == parts[2]) == (parts[1] == "==")
}
