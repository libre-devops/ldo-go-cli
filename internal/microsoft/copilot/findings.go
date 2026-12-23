package copilot

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// The levels of a finding: a Fail is something the platform refuses, or a rule the package
// breaks; a Warn something that works but a reviewer or a store would object to; an Info
// what was found and how it was read (which schema version, which spelling of a key
// Microsoft writes two ways).
const (
	Fail = "FAIL"
	Warn = "WARN"
	Info = "INFO"
)

// Levels are the levels of a finding, the worst first.
var Levels = []string{Fail, Warn, Info}

// Finding is one thing a check found: its Level, the File it is in (a path, or
// archive.zip!member for a file inside a zip), the Path to the value in that file
// ($.copilotAgents.declarativeAgents[0].file, or empty for the file as a whole), the Rule
// it comes from (a short name such as schema or skill-name) and the Message it gives.
type Finding struct {
	Level   string
	File    string
	Path    string
	Rule    string
	Message string
}

// Failed reports whether any of findings is a Fail.
func Failed(findings []Finding) bool {
	return slices.ContainsFunc(findings, func(found Finding) bool { return found.Level == Fail })
}

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// jsonPath is the keys and item numbers from a document's top to a value, written as a
// JSON path: $.copilotAgents.declarativeAgents[0].file, and a key that is not a plain name
// in brackets, $['@odata.type'].
func jsonPath(path value.Path) string {
	var written strings.Builder
	written.WriteByte('$')
	for _, step := range path {
		switch v := step.(type) {
		case int:
			written.WriteString("[" + strconv.Itoa(v) + "]")
		case string:
			if plainKey.MatchString(v) {
				written.WriteString("." + v)
				continue
			}
			written.WriteString("['" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(v) + "']")
		}
	}
	return written.String()
}

// report is findings, gathered one file at a time.
type report struct {
	findings []Finding
}

// file is where findings about the file name go.
func (r *report) file(name string) fileReport { return fileReport{r, name} }

// fileReport notes findings in one file, each at a path in it: no path for the file whole.
type fileReport struct {
	report *report
	name   string
}

func (f fileReport) fail(path value.Path, rule, message string) { f.note(Fail, path, rule, message) }

func (f fileReport) warn(path value.Path, rule, message string) { f.note(Warn, path, rule, message) }

func (f fileReport) info(path value.Path, rule, message string) { f.note(Info, path, rule, message) }

func (f fileReport) note(level string, path value.Path, rule, message string) {
	where := ""
	if len(path) > 0 {
		where = jsonPath(path)
	}
	f.report.findings = append(f.report.findings, Finding{level, f.name, where, rule, message})
}
