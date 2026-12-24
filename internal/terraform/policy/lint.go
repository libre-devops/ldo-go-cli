package policy

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// What the Libre DevOps standard for Terraform policies asks for, most of which tfpolicy
// accepts a policy without: https://libredevops.org/docs/documents/terraform-policy-standards.
// The files are only read, so no tool is needed.

// Rule is one thing the standard asks for: its Name, and what it Asks.
type Rule struct {
	Name string
	Asks string
}

// Rules are what Lint checks.
var Rules = []Rule{
	{"enforce_missing", "a policy has an enforce block, or it does nothing"},
	{"error_message_missing", "an enforce block has an error_message, which tells whoever it stops why"},
	{"enforcement_level_missing", "a policy says its enforcement_level; without one, the level is mandatory"},
	{"provider_missing", "a file with resource or provider policies says which providers they are for"},
	{"provider_version_open", "a provider has a source, and a version with a lowest and a highest"},
	{"input_incomplete", "an input has a type, a description and a default"},
	{"name_not_snake_case", "policies, inputs, locals and mocks are named in snake_case"},
	{"targets_missing", "a test file says which policies it tests, or every one in the folder judges it"},
	{"target_unknown", "a target is the whole name of a policy file that is there, because a folder or part of a name " +
		"matches others too"},
	{"mock_repeated", "two mocks of one type in a file do not share a name"},
	{"mock_never_runs", "a mock that expects a failure is not skipped, or it is never judged"},
	{"file_not_read", "a policy or test file is HCL and has the exact ending, or it is passed over"},
	{"file_unreadable", "a policy or test file is HCL that can be read"},
}

var (
	snakeCase = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	quoted    = regexp.MustCompile(`"([^"]*)"`)
	// The parts of a version that give it a lowest and a highest. An exact one gives both,
	// and so does ~> 5.0; ~> 5 has no highest, as its last number is the one that may go up.
	lowest  = regexp.MustCompile(`^` + white + `*(>|~>|=|v?\p{Nd})`)
	highest = regexp.MustCompile(`^` + white + `*(<|~>` + white + `*v?\p{Nd}+\.|=|v?\p{Nd})`)
	// mocks are the types of block a test makes up.
	mocks = []string{"resource", "data", "module", "provider"}
)

// Lint is every place a rule is broken, file by file in the order of the text, apart from the
// rules in exclude, with a warning for each linked folder, as nothing looks in it. An Input
// error when there is no such rule.
func Lint(tree *Tree, exclude []string) (Report, error) {
	if err := RequireRules(exclude); err != nil {
		return Report{}, err
	}
	sources := map[string]*Source{}
	for _, source := range tree.Sources {
		sources[source.Path] = source
	}
	report := Report{}
	for _, path := range tree.Files {
		found := []Finding{{Check: checkLint, Path: path, Rule: "file_not_read", Message: notRead(path)}}
		if source := sources[path]; source != nil {
			found = lintFile(source, tree)
		}
		for _, finding := range found {
			if !slices.Contains(exclude, finding.Rule) {
				report.Findings = append(report.Findings, finding)
			}
		}
	}
	for _, link := range tree.Links {
		report.Warnings = append(report.Warnings, link+" is a link, which is not followed, so nothing in it is checked.")
	}
	return report, nil
}

// RequireRules is an Input error that names every rule, when any of names is not one.
func RequireRules(names []string) error {
	known := make([]string, len(Rules))
	for index, rule := range Rules {
		known[index] = rule.Name
	}
	var unknown []string
	for _, name := range names {
		if !slices.Contains(known, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	return errs.Inputf("Unknown rule: %s. The rules are %s", strings.Join(unknown, ", "), strings.Join(known, ", "))
}

func notRead(path string) string {
	if len(ending([]string{path}, jsonEndings...)) > 0 {
		return "write it in HCL, because tfpolicy reads it but these checks do not"
	}
	return "name it " + PolicyEnding + " or " + TestEnding + ", or it is passed over"
}

// faults gathers the rules one file breaks, each with where in its text that is.
type faults struct {
	path  string
	found []fault
}

type fault struct {
	start   int
	finding Finding
}

func (f *faults) add(rule string, start, line int, message string) {
	f.found = append(f.found, fault{start, Finding{Check: checkLint, Path: f.path, Line: line, Rule: rule, Message: message}})
}

// block adds a rule that a block breaks, and value one that a value does.
func (f *faults) block(rule string, block *Block, message string) {
	f.add(rule, block.Start, block.Line, message)
}

func (f *faults) value(rule string, value Value, message string) {
	f.add(rule, value.Start, value.Line, message)
}

// lintFile is what is wrong in one file, in the order of its text.
func lintFile(source *Source, tree *Tree) []Finding {
	f := &faults{path: source.Path}
	switch {
	case source.Err != nil:
		f.add("file_unreadable", 0, source.Err.Line, source.Err.Reason)
	case source.IsTest():
		f.targets(source.Body, tree.policiesFor(source.Path))
		f.mocks(source.Body)
		f.locals(source.Body)
	default:
		f.policies(source)
		f.inputs(source.Body)
		f.providers(source.Body)
		f.locals(source.Body)
	}
	slices.SortStableFunc(f.found, func(a, b fault) int { return a.start - b.start })
	findings := make([]Finding, len(f.found))
	for index, item := range f.found {
		findings[index] = item.finding
	}
	return findings
}

func (f *faults) policies(source *Source) {
	for _, policy := range source.Policies() {
		name := policy.Name()
		if !snakeCase.MatchString(name) {
			f.block("name_not_snake_case", policy, notSnakeCase(policy.Type, name))
		}
		if !policy.Has("enforcement_level") {
			f.block("enforcement_level_missing", policy, "'"+name+"' does not say its enforcement_level, so it is mandatory")
		}
		enforces := policy.Of("enforce")
		if len(enforces) == 0 {
			f.block("enforce_missing", policy, "'"+name+"' has no enforce block, so it does nothing")
		}
		for _, enforce := range enforces {
			if !enforce.Has("error_message") {
				f.block("error_message_missing", enforce, "'"+name+"' does not say what is wrong when it fails")
			}
		}
	}
}

func (f *faults) inputs(body *Body) {
	for _, input := range body.Of("input") {
		if !snakeCase.MatchString(input.Name()) {
			f.block("name_not_snake_case", input, notSnakeCase("input", input.Name()))
		}
		var missing []string
		for _, name := range []string{"type", "description", "default"} {
			if !input.Has(name) {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			f.block("input_incomplete", input, "input '"+input.Name()+"' has no "+strings.Join(missing, " or "))
		}
	}
}

func (f *faults) locals(body *Body) {
	for _, block := range body.AllBlocks() {
		if block.Type != "locals" {
			continue
		}
		for _, local := range block.Attributes {
			if !snakeCase.MatchString(local.Name) {
				f.value("name_not_snake_case", local.Value, notSnakeCase("local", local.Name))
			}
		}
	}
}

func (f *faults) providers(body *Body) {
	var required []Attribute
	for _, policy := range body.Of("policy") {
		for _, providers := range policy.Of("required_providers") {
			required = append(required, providers.Attributes...)
		}
	}
	judged := body.Of("resource_policy", "provider_policy")
	if len(judged) > 0 && len(required) == 0 {
		f.block("provider_missing", judged[0], "say which providers these policies are for, in policy { required_providers { } }")
	}
	for _, provider := range required {
		if !isClosed(provider.Value) {
			f.value("provider_version_open", provider.Value, "give "+provider.Name+" a source and a version closed at both ends, "+
				`such as ">= 5.0.0, < 6.0.0"`)
		}
	}
}

// isClosed reports whether a provider has a source, and a version with a lowest and a highest.
func isClosed(provider Value) bool {
	ends := strings.Split(provider.Field("version"), ",")
	return slices.ContainsFunc(ends, lowest.MatchString) && slices.ContainsFunc(ends, highest.MatchString) &&
		provider.Field("source") != ""
}

// targets looks at what a test file says it tests. policies is the folder targets start from.
func (f *faults) targets(body *Body, policies string) {
	var lists []Value
	for _, block := range body.Of("policytest") {
		if targets, has := block.Get("targets"); has {
			lists = append(lists, targets)
		}
	}
	if !slices.ContainsFunc(lists, namesAny) {
		f.add("targets_missing", 0, 1, `say which policies this tests: policytest { targets = ["name.policy.hcl"] }`)
	}
	for _, targets := range lists {
		for _, target := range quoted.FindAllStringSubmatch(targets.Bare, -1) {
			if !isPolicyFile(policies, target[1]) {
				f.value("target_unknown", targets, "there is no policy file '"+target[1]+"'; a target starts from the folder of the policies")
			}
		}
	}
}

// namesAny reports whether a list of targets is more than null or an empty one.
func namesAny(targets Value) bool {
	inBrackets, opens := strings.CutPrefix(targets.Bare, "[")
	inBrackets, closes := strings.CutSuffix(inBrackets, "]")
	return targets.Bare != "null" && (!opens || !closes || util.PythonStrip(inBrackets) != "")
}

// isPolicyFile reports whether target is the name of a policy file that is there, capitals
// included even where the file system takes a file by any.
func isPolicyFile(policies, target string) bool {
	path := pathlib.Text(target)
	if !filepath.IsAbs(path) {
		path = pathlib.Join(policies, path)
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil { // no such folder, or a name no file can have
		return false
	}
	named := func(entry os.DirEntry) bool { return entry.Name() == filepath.Base(path) }
	return slices.ContainsFunc(entries, named) && strings.HasSuffix(path, PolicyEnding) && pathlib.IsFile(path)
}

func (f *faults) mocks(body *Body) {
	seen := map[string]bool{}
	for _, mock := range body.Of(mocks...) {
		if !snakeCase.MatchString(mock.Name()) {
			f.block("name_not_snake_case", mock, notSnakeCase(mock.Type, mock.Name()))
		}
		whole := strings.Join(append([]string{mock.Type}, mock.Labels...), " ")
		if seen[whole] {
			f.block("mock_repeated", mock, "there is another "+whole+" above")
		}
		seen[whole] = true
		if isSet(mock, "skip") && isSet(mock, "expect_failure") {
			f.block("mock_never_runs", mock, whole+" is skipped, so the failure it expects is never looked for")
		}
	}
}

func isSet(mock *Block, name string) bool {
	value, has := mock.Get(name)
	return has && value.Bare != "false"
}

func notSnakeCase(kind, name string) string { return kind + " '" + name + "' is not in snake_case" }
