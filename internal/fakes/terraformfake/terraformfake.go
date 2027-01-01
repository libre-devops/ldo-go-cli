// Package terraformfake is a made-up Terraform module on disk, policies about one and their
// tests, and stand-ins for the tools run on them: terraform fmt and its provider schema,
// terraform-docs and tfpolicy, found on a fake PATH only when a test says they are there.
package terraformfake

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The module's files, as written: its variables and outputs out of order.
const (
	Variables = `# The region, as Azure names it.
variable "location" {
  type        = string
  description = <<-EOT
  Where it goes.
}
  EOT
}

variable "name" {
  type = string
}

variable "Environment" {
  type    = string
  default = "${upper("dev")}"
}
`
	Outputs = `output "id" {
  value = azurerm_resource_group.this.id
}

output "fqdn" {
  value = { for name, host in var.hosts : name => "${host}.example.test" }
}
`
	Header    = "# A module\n\nWhat it makes.\n"
	Readme    = "# Old title\n\n<!-- BEGIN_TF_DOCS -->\nold tables\n<!-- END_TF_DOCS -->\n"
	Generated = "<!-- BEGIN_TF_DOCS -->\n## Inputs\n<!-- END_TF_DOCS -->\n"
)

// WriteModule writes a module in folder, its variables and outputs out of order, with an
// example beneath it and a downloaded module in .terraform.
func WriteModule(t testing.TB, folder string) string {
	t.Helper()
	return write(t, folder, map[string]string{
		"variables.tf":                          Variables,
		"outputs.tf":                            Outputs,
		"HEADER.md":                             Header,
		"README.md":                             Readme,
		"examples/minimal/variables.tf":         "variable \"b\" {}\nvariable \"a\" {}\n",
		"examples/minimal/HEADER.md":            "# The minimal example\n",
		".terraform/modules/other/variables.tf": "variable \"z\" {}\nvariable \"y\" {}\n",
	})
}

// write writes files by their paths below folder, and gives the folder.
func write(t testing.TB, folder string, files map[string]string) string {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// Refused is what the terraform fmt here cannot read, though it splits into attributes and
// blocks.
const Refused = "= ="

// The providers of the shared coverage cases, by their addresses.
const (
	Example = "registry.terraform.io/hashicorp/example"
	Pause   = "registry.terraform.io/hashicorp/pause"
)

// Lock is what terraform init writes beside a module: the version of each provider it chose.
const Lock = `# This file is maintained automatically by "terraform init".
# Manual edits may be lost in future updates.

provider "` + Example + `" {
  version     = "1.2.3"
  constraints = ">= 1.0.0"
  hashes = [
    "h1:6hxW2mbiFxqoI6MyMn0vIDqFXpYHoIsA4UjS0pDe3Ko=",
  ]
}

provider "` + Pause + `" {
  version = "0.4.0"
  hashes = [
    "h1:Vb0nOYXoXo3zTHgzHXLkVUGTU6qZPhEDQ1rkJzZJt7c=",
  ]
}
`

// NotInitialised is what terraform says, in a box, when asked for the schema of a folder it
// has not initialised.
const NotInitialised = "\x1b[31m╷\x1b[0m\n" +
	"\x1b[31m│\x1b[0m \x1b[1m\x1b[31mError: \x1b[0m\x1b[1mInconsistent dependency lock file\x1b[0m\n" +
	"\x1b[31m│\x1b[0m To make the initial dependency selections, run:\n" +
	"\x1b[31m│\x1b[0m   terraform init\n" +
	"\x1b[31m╵\x1b[0m\n"

// schemaStore is where the terraform here keeps the schema of a folder it has initialised.
var schemaStore = filepath.Join(".terraform", "schema.json")

// CoverageSchema is the provider schema of the shared coverage cases, as terraform writes it.
func CoverageSchema(t testing.TB) string {
	t.Helper()
	schema, _ := sharedcases.File(t, "terraform-coverage").Get("schema")
	return jsontext.Dumps(schema, 0)
}

// CoverageCase is the shared coverage case of this name.
func CoverageCase(t testing.TB, name string) yamltext.Ordered {
	t.Helper()
	for _, found := range sharedcases.Cases(t, "terraform-coverage") {
		if sharedcases.Name(found) == name {
			return found
		}
	}
	t.Fatalf("no shared coverage case named %q", name)
	return nil
}

// WriteCase writes the module of a shared coverage case in folder: its files, and its
// exclusions when it has them. With initialised, as terraform init leaves it too: a lock
// file, and the schema of its providers where the terraform here finds it.
func WriteCase(t testing.TB, folder string, found yamltext.Ordered, initialised bool) string {
	t.Helper()
	files := map[string]string{}
	listed, _ := found.Get("files")
	held, _ := listed.(yamltext.Ordered)
	for _, pair := range held {
		files[pair.Key], _ = pair.Value.(string)
	}
	if exclusions, _ := found.Get("exclusions"); exclusions != nil {
		files[".schema-coverage.yaml"], _ = exclusions.(string)
	}
	if initialised {
		files[".terraform.lock.hcl"] = Lock
		files[filepath.ToSlash(schemaStore)] = CoverageSchema(t)
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	return write(t, folder, files)
}

// Tools stand in for PATH and for running a program: terraform fmt formats nothing (and
// says Formatted), or with -list=false drops the blanks that end a line in .tf files;
// terraform-docs writes Generated between a README's markers, or with --output-check fails
// as the real one does when the README differs; terraform providers schema writes the schema
// of a folder WriteCase initialised, and fails as the real one does in any other; and
// tfpolicy judges policies as the real one does, with no provider and no network.
type Tools struct {
	mu        sync.Mutex
	present   []string
	calls     [][]string
	Formatted []string
	// Broken makes terraform-docs fail with this on stderr.
	Broken string
}

// New is the tools, with present on PATH.
func New(present ...string) *Tools { return &Tools{present: present} }

// LookPath finds a present tool in /usr/bin.
func (t *Tools) LookPath(name string) (string, error) {
	if slices.Contains(t.present, name) {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New(name + " not found")
}

// Calls are each program run, with its arguments.
func (t *Tools) Calls() [][]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.calls)
}

// Run runs a program, as its fake.
func (t *Tools) Run(_ context.Context, request process.Request) (process.Result, error) {
	t.mu.Lock()
	t.calls = append(t.calls, append([]string{request.Path}, request.Args...))
	t.mu.Unlock()
	if strings.HasSuffix(request.Path, "terraform-docs") {
		return t.docs(request.Args)
	}
	if strings.HasSuffix(request.Path, "tfpolicy") {
		return judge(request.Args)
	}
	if slices.Contains(request.Args, "providers") {
		return schemaOf(strings.TrimPrefix(request.Args[0], "-chdir="))
	}
	if slices.Contains(request.Args, "-list=false") {
		return format(request)
	}
	var out strings.Builder
	for _, file := range t.Formatted {
		out.WriteString(file + "\n")
	}
	return process.Result{Stdout: out.String()}, nil
}

// schemaOf is the provider schema of a folder WriteCase initialised: any other fails as the
// real terraform does.
func schemaOf(folder string) (process.Result, error) {
	data, err := os.ReadFile(filepath.Join(folder, schemaStore))
	if err != nil {
		return process.Result{ExitCode: 1, Stderr: NotInitialised}, nil
	}
	return process.Result{Stdout: string(data)}, nil
}

func (t *Tools) docs(args []string) (process.Result, error) {
	if t.Broken != "" {
		return process.Result{ExitCode: 1, Stderr: t.Broken}, nil
	}
	folder := args[len(args)-1]
	name := "README.md"
	if at := slices.Index(args, "--output-file"); at >= 0 {
		name = args[at+1]
	}
	readme := filepath.Join(folder, name)
	data, err := os.ReadFile(readme)
	if err != nil {
		return process.Result{ExitCode: 1, Stderr: err.Error()}, nil
	}
	text := string(data)
	wanted := text[:strings.Index(text, "<!-- BEGIN_TF_DOCS -->")] + Generated
	if slices.Contains(args, "--output-check") {
		if text != wanted {
			return process.Result{ExitCode: 1, Stderr: "Error: " + readme + " is out of date\n"}, nil
		}
		return process.Result{}, nil
	}
	if err := os.WriteFile(readme, []byte(wanted), 0o644); err != nil {
		return process.Result{}, err
	}
	return process.Result{Stdout: readme + " updated successfully\n"}, nil
}

// blanksAtLineEnd are what the fake terraform fmt takes away.
var blanksAtLineEnd = regexp.MustCompile(`[ \t]+(\r?\n)`)

// format formats the files in the folder that is the last argument. As the real one does, it
// fails, once it has formatted the rest, when a file holds what terraform cannot read
// (Refused), which it calls by the way there from PWD, and it passes over hidden files.
func format(request process.Request) (process.Result, error) {
	folder, here := request.Args[len(request.Args)-1], ""
	for _, pair := range request.Env {
		if value, is := strings.CutPrefix(pair, "PWD="); is {
			here = value
		}
	}
	var said strings.Builder
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && path != folder && !slices.Contains(request.Args, "-recursive"):
			return filepath.SkipDir
		case entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(path, ".tf"):
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), Refused) {
			way, _ := filepath.Rel(here, path)
			said.WriteString("\x1b[31mError: Invalid expression\x1b[0m on " + way + " line 1\n")
			return nil
		}
		return os.WriteFile(path, blanksAtLineEnd.ReplaceAll(data, []byte("$1")), 0o644)
	})
	if said.Len() > 0 {
		return process.Result{ExitCode: 2, Stderr: said.String()}, err
	}
	return process.Result{}, err
}
