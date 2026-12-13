package policy

import (
	"fmt"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

// Testing Azure Policy definitions offline: evaluate each definition against the resources
// its test file gives, and check each outcome is the one the case expects.
//
// A definition is a JSON or YAML file (LoadDefinition reads every shape). Its tests are a
// YAML file with the same name anywhere under the tests folder, so the names must be
// unique:
//
//	parameters:                    # optional: values for every case
//	  effect: Deny
//	cases:
//	  - name: A storage account open to the internet
//	    description: why it should be denied   # optional
//	    resource:                  # as Resource Manager returns it
//	      type: Microsoft.Storage/storageAccounts
//	      name: stapp
//	      properties: {publicNetworkAccess: Enabled}
//	    parameters: {}             # optional: values for this case, over the file's
//	    related: []                # optional: what an IfNotExists effect looks for
//	    request: {}                # optional: what requestContext() gives
//	    expect: Deny               # an effect, compliant, not_applicable or failed

var (
	definitionSuffixes = []string{".json", ".yaml", ".yml"}
	testSuffixes       = []string{".yaml", ".yml"}
	fileKeys           = []string{"parameters", "cases"}
	caseKeys           = []string{"name", "description", "resource", "parameters", "related", "request", "expect"}
)

// outcomes is every outcome a case may expect, by its name in lower case.
var outcomes = func() map[string]string {
	found := map[string]string{Compliant: Compliant, NotApplicable: NotApplicable, Failed: Failed}
	for key, name := range Effects {
		found[key] = name
	}
	return found
}()

// Case is one test case: what to evaluate, and the outcome expected.
type Case struct {
	Name       string
	Resource   any
	Expect     string
	Parameters object
	Related    []any
	Request    object
	Where      string
}

// Tested is a definition and its test cases, or what stops it being tested.
type Tested struct {
	Definition *Definition
	Path       string
	Tests      string
	Cases      []Case
	Problems   []string
}

// Name is the definition's name, or its file's when it could not be read.
func (t *Tested) Name() string {
	if t.Definition != nil {
		return t.Definition.Name
	}
	return stemOf(t.Path)
}

// CaseResult is what one case found: the outcome, whether it was the one expected, and
// why not.
type CaseResult struct {
	Definition string
	Case       string
	Expected   string
	Outcome    string
	Passed     bool
	Detail     string
	Where      string
	Result     *Result
}

// FindDefinitions is every definition file given, or under a folder given, in order. It
// is an Input error for a path that is neither, and for no files at all.
func FindDefinitions(paths []string) ([]string, error) {
	found := []string{}
	for _, given := range paths {
		path := pathText(given)
		switch {
		case isFolder(path):
			found = append(found, filesUnder(path, definitionSuffixes...)...)
		case isFile(path):
			found = append(found, path)
		default:
			return nil, errs.Inputf("%s is neither a file nor a folder", path)
		}
	}
	if len(found) == 0 {
		return nil, errs.Inputf("no definition files (.json, .yaml or .yml) were found")
	}
	return found, nil
}

// FindTests is every test file under folder, by its name in lower case. It is an Input
// error for a folder that is not one, and for two files of one name.
func FindTests(folder string) (map[string]string, error) {
	folder = pathText(folder)
	if !isFolder(folder) {
		return nil, errs.Inputf("%s is not a folder of test files", folder)
	}
	found := map[string]string{}
	for _, path := range filesUnder(folder, testSuffixes...) {
		key := strings.ToLower(stemOf(path))
		if earlier, seen := found[key]; seen {
			return nil, errs.Inputf("%s and %s have one name, so neither can be matched to a definition", earlier, path).
				WithHint("a definition is named by its file: give each test file its definition's name")
		}
		found[key] = path
	}
	return found, nil
}

// LoadSuite is each definition with its cases, read from the test file of its name. A
// definition that cannot be read, has no tests, or whose tests have problems carries them;
// a test file that cannot be read is an Input error.
func LoadSuite(paths []string, testsFolder string) ([]*Tested, error) {
	tests, err := FindTests(testsFolder)
	if err != nil {
		return nil, err
	}
	suite := []*Tested{}
	for _, given := range paths {
		path := pathText(given)
		tested := &Tested{Path: path, Cases: []Case{}, Problems: []string{}}
		if tested.Definition, err = LoadDefinition(path); err != nil {
			tested.Problems = append(tested.Problems, err.Error())
		}
		testFile, found := tests[strings.ToLower(stemOf(path))]
		switch {
		case !found:
			tested.Problems = append(tested.Problems, fmt.Sprintf("no test file named %s.yaml under %s", stemOf(path), pathText(testsFolder)))
		case tested.Definition != nil:
			tested.Tests = testFile
			cases, problems, err := ReadCases(testFile)
			if err != nil {
				return nil, err
			}
			tested.Cases = cases
			tested.Problems = append(tested.Problems, problems...)
		}
		suite = append(suite, tested)
	}
	return suite, nil
}

// ReadCases is the cases in the test file path, and what is wrong with it, each with its
// place. It is an Input error when the file cannot be read.
func ReadCases(path string) ([]Case, []string, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return nil, nil, err
	}
	scanned := yamlreader.Scan(file.Text)
	if scanned.Err != nil || scanned.Places == nil {
		return []Case{}, []string{fmt.Sprintf("%s: %v", path, scanned.Err)}, nil
	}
	places := scanned.Places
	where := func(at ...any) string {
		line, column := places.At(0, value.Path(at), false)
		return fmt.Sprintf("%s:%d:%d", path, line, column)
	}
	document, isObject := value.Normal(scanned.Documents[0]).(object)
	listed, isList := get(document, "cases").([]any)
	if !isObject || !isList {
		return []Case{}, []string{path + ": a test file is a map with a list of cases"}, nil
	}
	problems := []string{}
	for _, key := range document.Keys() {
		if !contains(fileKeys, key) {
			problems = append(problems, fmt.Sprintf("%s: %s is not a key of a test file", where(key), util.PythonRepr(key)))
		}
	}
	shared := object{}
	if given := get(document, "parameters"); truthy(given) {
		if mapping, ok := given.(object); ok {
			shared = mapping
		} else {
			problems = append(problems, where("parameters")+": parameters is a map of names and values")
		}
	}
	cases := []Case{}
	names := map[string]bool{}
	for number, raw := range listed {
		at := func(steps ...any) string { return where(append([]any{"cases", number}, steps...)...) }
		read, found := readCase(raw, shared, at)
		problems = append(problems, found...)
		if read == nil {
			continue
		}
		if names[fold(read.Name)] {
			problems = append(problems, fmt.Sprintf("%s: another case is named %s", read.Where, util.PythonRepr(read.Name)))
		}
		names[fold(read.Name)] = true
		cases = append(cases, *read)
	}
	if len(cases) == 0 && len(problems) == 0 {
		problems = append(problems, path+": the file has no cases")
	}
	return cases, problems, nil
}

func contains(items []string, wanted string) bool {
	for _, item := range items {
		if item == wanted {
			return true
		}
	}
	return false
}

func readCase(raw any, shared object, where func(...any) string) (*Case, []string) {
	mapping, ok := raw.(object)
	if !ok {
		return nil, []string{where() + ": a case is a map"}
	}
	problems := []string{}
	for _, key := range mapping.Keys() {
		if !contains(caseKeys, key) {
			problems = append(problems, fmt.Sprintf("%s: %s is not a key of a case", where(key), util.PythonRepr(key)))
		}
	}
	for _, key := range []string{"name", "resource", "expect"} {
		if !mapping.Has(key) {
			problems = append(problems, where()+": the case has no "+key)
		}
	}
	written, hasExpect := mapping.Get("expect")
	expectText := ""
	if hasExpect {
		expectText = pyStr(written)
	}
	expect, known := outcomes[strings.ToLower(expectText)]
	if hasExpect && !known {
		problems = append(problems, fmt.Sprintf("%s: expect is an effect, compliant, not_applicable or failed, not %s",
			where("expect"), pyRepr(written)))
	}
	parameters, parametersOK := givenOr(mapping, "parameters", object{}).(object)
	related, relatedOK := givenOr(mapping, "related", []any{}).([]any)
	request, requestOK := givenOr(mapping, "request", object{}).(object)
	if !parametersOK || !relatedOK || !requestOK {
		problems = append(problems, where()+": parameters and request are maps, related is a list")
	}
	if len(problems) > 0 || !known {
		return nil, problems
	}
	merged := append(object{}, shared...)
	for _, pair := range parameters {
		merged = merged.Set(pair.Key, pair.Value)
	}
	name, _ := mapping.Get("name")
	resource, _ := mapping.Get("resource")
	return &Case{Name: pyStr(name), Resource: resource, Expect: expect, Parameters: merged, Related: related,
		Request: request, Where: where()}, nil
}

// givenOr is mapping[key], or empty when it is left empty (related:); one given is kept,
// to be checked.
func givenOr(mapping object, key string, empty any) any {
	held, _ := mapping.Get(key)
	if held == nil {
		return empty
	}
	return held
}

// RunSuite is each case's result, in order, or a failing result for each problem. With
// only, just the cases of that name (in any case).
func RunSuite(suite []*Tested, catalogue *Catalogue, now time.Time, only string) []CaseResult {
	results := []CaseResult{}
	for _, tested := range suite {
		for _, problem := range tested.Problems {
			results = append(results, CaseResult{Definition: tested.Name(), Detail: problem})
		}
		if tested.Definition == nil {
			continue
		}
		for _, item := range tested.Cases {
			if only != "" && fold(item.Name) != fold(only) {
				continue
			}
			results = append(results, RunCase(tested.Definition, item, catalogue, now))
		}
	}
	return results
}

// RunCase is what one case finds: its outcome, against the one it expects.
func RunCase(definition *Definition, item Case, catalogue *Catalogue, now time.Time) CaseResult {
	result, err := evaluateCase(definition, item, catalogue, now)
	if err != nil {
		detail := err.Error()
		if hint := errs.HintOf(err); hint != "" {
			detail += " (" + hint + ")"
		}
		return CaseResult{Definition: definition.Name, Case: item.Name, Expected: item.Expect, Outcome: "error",
			Detail: detail, Where: item.Where}
	}
	passed := result.Outcome == item.Expect
	detail := ""
	if !passed {
		detail = result.Reason
	}
	return CaseResult{Definition: definition.Name, Case: item.Name, Expected: item.Expect, Outcome: result.Outcome,
		Passed: passed, Detail: detail, Where: item.Where, Result: result}
}

func evaluateCase(definition *Definition, item Case, catalogue *Catalogue, now time.Time) (*Result, error) {
	values, err := ResolveParameters(definition, item.Parameters)
	if err != nil {
		return nil, err
	}
	resource, err := ResourceFrom(item.Resource, item.Where+" the resource")
	if err != nil {
		return nil, err
	}
	related := []*Resource{}
	for number, raw := range item.Related {
		found, err := ResourceFrom(raw, fmt.Sprintf("%s related resource %d", item.Where, number+1))
		if err != nil {
			return nil, err
		}
		related = append(related, found)
	}
	settings := Settings{Parameters: values, Catalogue: catalogue, Now: now, Related: related, Request: item.Request,
		Explain: true}
	return Evaluate(definition, resource, settings)
}
