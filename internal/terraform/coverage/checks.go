package coverage

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
)

// A module checked against the schema of its providers: every resource in the .tf files of
// its own folder, what each leaves out or should not set, the gaps it lists on purpose, and
// the entries of that list which are no gap any more.

// Stale is an entry of the exclusions file that excludes nothing.
const Stale = "stale_exclusion"

const notAGap = "it is excluded but is not a gap any more: remove the entry"

// whatToDo is what to do about each kind of problem in a resource.
var whatToDo = map[string]string{
	Missing: "the provider has it and the module never sets it: expose it, or list it in " + File +
		" with the reason",
	Deprecated: "the provider has deprecated it: stop setting it",
	Unknown:    "the provider's schema has no such argument or block: remove it",
	NoTimeouts: "the resource takes a timeouts block and has none: add one",
}

// Problem is one thing to put right: the File and Line of the resource (the exclusions file,
// and no line, for an entry of it), the Resource as its type and name, the Kind of problem,
// the Path of the argument or block (an entry's whole path), the Provider the resource type
// comes from, and the Message: what to do about it.
type Problem struct {
	File     string
	Line     int
	Resource string
	Kind     string
	Path     string
	Provider string
	Message  string
}

// Provider is a provider a module was held against, by its address, and its version: ""
// when it is not known.
type Provider struct {
	Address string
	Version string
}

// Report is what a check of one module found: its Problems; how many resource blocks were
// Checked; how many entries of the exclusions file each hid a gap (Excluded); how many
// deprecated arguments and blocks are LeftOut, which is as it should be; the Providers of
// the resources checked, in order of address; and Warnings of what could not be checked.
type Report struct {
	Folder    string
	Problems  []Problem
	Checked   int
	Excluded  int
	LeftOut   int
	Providers []Provider
	Warnings  []string
}

// Summary is the check in one line, worded as the script this replaces worded it.
func (r *Report) Summary() string {
	return fmt.Sprintf("schema coverage: %d resource blocks checked, %d problems, %d documented exclusions, "+
		"%d deprecated arguments left out", r.Checked, len(r.Problems), r.Excluded, r.LeftOut)
}

// VersionOf is the version of the provider at address: "" when it is not known, or the
// module was not held against it.
func (r *Report) VersionOf(address string) string {
	for _, provider := range r.Providers {
		if provider.Address == address {
			return provider.Version
		}
	}
	return ""
}

// found is what a check has found so far.
type found struct {
	problems  []Problem
	reported  map[string]string // a problem's kind, by its path
	types     []string
	used      []string
	unchecked map[string]int
	checked   int
	leftOut   int
}

// Check holds every resource in folder's own .tf files against schema.
//
// A resource whose type the schema does not have is not checked, and a warning says so,
// unless it is Terraform's own terraform_data. Folders beneath are not looked in. An Input
// error when the folder has no .tf file, or one that cannot be read.
func Check(folder string, schema *Schema) (*Report, error) {
	files, err := moduleFiles(folder)
	if err != nil {
		return nil, err
	}
	exclusions, err := ReadExclusions(folder)
	if err != nil {
		return nil, err
	}
	so := &found{reported: map[string]string{}, unchecked: map[string]int{}}
	for _, file := range files {
		resources, err := resourcesOf(file)
		if err != nil {
			return nil, err
		}
		for _, resource := range resources {
			so.check(file, resource, schema, exclusions)
		}
	}
	for _, key := range sortedKeys(exclusions) {
		if !slices.Contains(so.used, key) {
			so.problems = append(so.problems, Problem{File: filepath.Join(folder, File), Kind: Stale, Path: key,
				Message: so.whyStale(key, schema)})
		}
	}
	report := &Report{Folder: folder, Problems: so.problems, Checked: so.checked, Excluded: len(so.used), LeftOut: so.leftOut}
	for _, kind := range so.types {
		address := schema.Resources[kind].Provider
		if !slices.ContainsFunc(report.Providers, func(held Provider) bool { return held.Address == address }) {
			report.Providers = append(report.Providers, Provider{Address: address, Version: schema.Versions[address]})
		}
	}
	slices.SortFunc(report.Providers, func(a, b Provider) int { return strings.Compare(a.Address, b.Address) })
	for _, kind := range sortedKeys(so.unchecked) {
		report.Warnings = append(report.Warnings, unchecked(kind, so.unchecked[kind]))
	}
	return report, nil
}

// moduleFiles are the .tf files of folder itself, in name order.
func moduleFiles(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	var files []string
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		if info, statErr := os.Stat(path); strings.HasSuffix(entry.Name(), ".tf") && statErr == nil && info.Mode().IsRegular() {
			files = append(files, path)
		}
	}
	if err != nil || len(files) == 0 {
		return nil, errs.Inputf("%s has no .tf files", folder).WithHint("give a module's own folder")
	}
	return files, nil
}

// resourcesOf are the resource blocks of file, in the order written.
func resourcesOf(file string) ([]*terraform.Block, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, errs.Inputf("cannot read %s: %s", file, textfiles.OSFault(err, file))
	}
	text, fault := textfiles.Decode(data)
	if fault != "" {
		return nil, errs.Inputf("cannot read %s: %s", file, fault)
	}
	body, err := terraform.Read(text)
	if err != nil {
		return nil, errs.Inputf("%s: %s", file, err.Error()).WithHint("check it is valid Terraform: terraform validate")
	}
	var resources []*terraform.Block
	for _, block := range body.Of("resource") {
		if len(block.Labels) == 2 {
			resources = append(resources, block)
		}
	}
	return resources, nil
}

func (so *found) check(file string, resource *terraform.Block, schema *Schema, exclusions map[string]string) {
	kind, name := resource.Labels[0], resource.Labels[1]
	known, has := schema.Resources[kind]
	if !has {
		if !slices.Contains(builtInTypes, kind) {
			so.unchecked[kind]++
		}
		return
	}
	so.checked++
	if !slices.Contains(so.types, kind) {
		so.types = append(so.types, kind)
	}
	for _, gap := range Gaps(known.Block, &resource.Body, "") {
		key := kind + "." + gap.Path
		_, excluded := exclusions[key]
		switch {
		case gap.Kind == LeftOut:
			so.leftOut++
		case gap.Kind == Missing && excluded:
			if !slices.Contains(so.used, key) {
				so.used = append(so.used, key)
			}
		default:
			so.reported[key] = gap.Kind
			so.problems = append(so.problems, Problem{File: file, Line: resource.Line, Resource: kind + "." + name,
				Kind: gap.Kind, Path: gap.Path, Provider: known.Provider, Message: whatToDo[gap.Kind]})
		}
	}
}

func unchecked(kind string, count int) string {
	blocks := "1 resource block"
	if count != 1 {
		blocks = fmt.Sprintf("%d resource blocks", count)
	}
	return fmt.Sprintf("%s of type %s not checked: the schema has no %s", blocks, kind, kind)
}

// whyStale is why the entry key of the exclusions file hides no gap, and what to do.
func (so *found) whyStale(key string, schema *Schema) string {
	kind, path, _ := strings.Cut(key, ".")
	if problem, reported := so.reported[key]; reported {
		fix := whatToDo[problem]
		fix = fix[strings.LastIndex(fix, ": ")+2:]
		return "it is excluded, but only what is missing can be, and this is " + problem + ": " + fix
	}
	if !slices.Contains(so.types, kind) {
		return "it is excluded, but no " + kind + " is checked in this module: a path starts with the resource type, " +
			"and names no resource"
	}
	spec, has := inSchema(schema.Resources[kind].Block, strings.Split(path, "."))
	switch {
	case !has:
		return "it is excluded, but " + kind + " has no such argument or block: check the path"
	case fields.Bool(spec["deprecated"]):
		return "it is excluded, but it is deprecated, and leaving that out is no gap: remove it"
	}
	return notAGap
}

// inSchema is what a resource's schema has at steps, a path through its nested blocks to an
// argument or a block, and whether it has anything there.
func inSchema(block fields.Object, steps []string) (fields.Object, bool) {
	for _, step := range steps[:len(steps)-1] {
		inner, has := fields.Map(block["block_types"])[step]
		if !has {
			return nil, false
		}
		block = fields.Map(fields.Map(inner)["block"])
	}
	last := steps[len(steps)-1]
	if argument, has := fields.Map(block["attributes"])[last]; has {
		return fields.Map(argument), true
	}
	if inner, has := fields.Map(block["block_types"])[last]; has {
		return fields.Map(fields.Map(inner)["block"]), true
	}
	return nil, false
}
