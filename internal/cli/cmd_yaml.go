package cli

import (
	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlcheck"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

// The yaml commands: show YAML tidy or as JSON, get values out of it, and check it.
//
// For YAML from anywhere: a pipeline, a Kubernetes manifest, a config file, a folder of
// them. It is read as YAML 1.2 reads it (core/yamlreader), so yes, on, 12:30 and
// 2026-09-24 stay text, as they do for yq; anchors and merges are filled in; and a custom
// tag, such as GitLab's !reference, is refused rather than guessed at. Paths are
// core/fieldpaths', as the json commands' are. check (core/yamlcheck) says where other
// readers, Terraform's yamldecode above all, read it differently.

// yamlSuffixes is what a folder's YAML files end in: a folder stands for every file under
// it with one of these.
var yamlSuffixes = []string{".yaml", ".yml"}

// yamlCommand is the yaml group: show, get and check.
func yamlCommand(rt *Runtime) *cobra.Command {
	group := newGroup("yaml", "YAML from anywhere: show it tidy or as JSON, get values out of it, and check it.")
	group.AddCommand(yamlShow(rt), yamlGet(rt), yamlCheck(rt))
	return group
}

func yamlShow(rt *Runtime) *cobra.Command {
	var writing documentWriting
	command := &cobra.Command{
		Use:   "show [FILE]",
		Short: "Show YAML from stdin or a file tidy, in colour on a terminal, or as JSON.",
		Long: "Show YAML from stdin or a file tidy, in colour on a terminal, or as JSON.\n\n" +
			"It writes what a YAML reader gets from it: anchors and merges filled in, each value typed as YAML 1.2 types it, " +
			"and comments left out. So " + brand.Command + " yaml show pipeline.yml shows what a job really holds after its " +
			"anchors, and --json gives it to jq.\n\n" +
			"A value YAML 1.1 read differently (yes, on, 010, 12:30) is quoted, so it reads the same either way. Errors name " +
			"the line and column.\n\n" +
			"FILE: A YAML file, of one document or several. Omit, or pass -, to read stdin.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := writing.check(); err != nil {
				return err
			}
			writing.paint.Root(rt, cmd)
			if err := unreadable("FILE", args...); err != nil {
				return err
			}
			writePlainly(rt)
			asJSON := writing.other
			if writing.compact && !asJSON {
				return errs.Inputf("--compact is for JSON: give --json with it")
			}
			source := stdinSource
			if len(args) == 1 {
				source = pathText(args[0])
			}
			found, err := loadYAML(rt, source)
			if err != nil {
				return err
			}
			if asJSON {
				for _, document := range found {
					if err := refuseNonFinite(document, sourceLabel(source), "", "leave out --json to see it as YAML"); err != nil {
						return err
					}
				}
			}
			writeDocuments(rt, found, writing.layout(!asJSON))
			return nil
		},
	}
	writing.add(command, "json", "Write it as JSON instead.", "Sort map keys.", "With --json: one line per document, no spaces.")
	return command
}

func yamlGet(rt *Runtime) *cobra.Command {
	common := &Common{}
	command := &cobra.Command{
		Use:   "get SOURCE PATH",
		Short: "Get values out of YAML, ready to pipe on.",
		Long: "Get values out of YAML, ready to pipe on.\n\n" +
			"From a file or stdin, each value comes out on its own: text as it is, with no quotes or escapes, and anything " +
			"else as JSON. So " + brand.Command + " yaml get deploy.yaml spec.template.spec gives a pod's spec to jq.\n\n" +
			"From a folder, or with -o, a table of each file, the path each value is at, and the value, e.g. " +
			brand.Command + " yaml get .github/workflows on.push.branches.\n\n" +
			"SOURCE: A YAML file, a folder (every .yaml and .yml file under it), or - for stdin.\n" +
			"PATH: What to get: jobs.build.steps, steps[0], steps[-1] (the last), steps[].name (each step's), " +
			`["key.with.dots"], or . for all of it.`,
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			load := func(file string) ([]any, error) { return loadYAML(rt, file) }
			return getValues(rt, common, args[0], args[1], yamlSuffixes, load)
		},
	}
	common.AddTable(command, "A table (FILE, PATH, VALUE) in this shape, instead of the values alone. Always a table for a folder.", true)
	return command
}

func yamlCheck(rt *Runtime) *cobra.Command {
	common := &Common{}
	var strict bool
	command := &cobra.Command{
		Use:   "check FILES...",
		Short: "Check YAML for what stops it being read, and for what its readers read differently.",
		Long: "Check YAML for what stops it being read, and for what its readers read differently.\n\n" +
			"Errors: what is not YAML, or is refused (a custom tag such as !Ref, a tab in the indentation, a key that is not " +
			"text), with its line and column. A file has one at most: reading stops there.\n\n" +
			"Warnings, each naming what the readers make of it. Terraform's yamldecode reads yes, no, on, off, y and n as " +
			"booleans (keys too, so on and yes are one key), rewrites the date 2026-09-24 as 2026-09-24T00:00:00Z, and " +
			"refuses .nan. YAML 1.1 (PyYAML, Ansible) reads 010 as 8 and 12:30 as 750. A key given twice is kept once. " +
			"Quoting a value keeps it text everywhere.\n\n" +
			"With --schema, each document is checked against a JSON Schema too, and each problem placed at the key or value " +
			"at fault: a key the schema does not have (naming the key meant, when one is close), a value it does not allow, " +
			"a key it needs. What the schema marks deprecated is a warning. A schema using what this cannot check (a $ref to " +
			"another file or a URL, unevaluatedProperties) is refused, naming it.\n\n" +
			"Exits 3 on an error, or with --strict a warning, so a build step can gate on it, e.g. " + brand.Command +
			" yaml check custom-detections/ --schema schema/custom-detection.schema.json --strict.\n\n" +
			"FILES: YAML files, folders (every .yaml and .yml file under each), or - for stdin.",
		Args: cobra.MinimumNArgs(1),
	}
	schema := schemaOption(command)
	command.RunE = func(cmd *cobra.Command, args []string) error {
		output, err := common.Output(rt)
		if err != nil {
			return err
		}
		if err := unreadable("FILES", args...); err != nil {
			return err
		}
		writePlainly(rt)
		paths, err := filesUnder(pathTexts(args), yamlSuffixes)
		if err != nil {
			return err
		}
		rules, err := readSchema(rt, *schema, cmd.Flags().Changed("schema"))
		if err != nil {
			return err
		}
		var found []fileNote
		for _, path := range paths {
			text, err := readYAML(rt, path)
			if err != nil {
				return err
			}
			found = append(found, notesOf(path, yamlcheck.Check(text, rules))...)
		}
		failures, warnings, err := checkTable(rt, found, len(paths), output, "")
		if err != nil {
			return err
		}
		if failures > 0 || (strict && warnings > 0) {
			return Attention
		}
		return nil
	}
	command.Flags().BoolVar(&strict, "strict", false, "Warnings fail the check too.")
	common.AddTable(command, "", false)
	return command
}

// readYAML is the text of a file, or of stdin for -.
func readYAML(rt *Runtime, source string) (string, error) {
	return readSource(rt, source, "YAML", "pipe some in, or name a file, e.g. "+brand.Command+" yaml show pipeline.yml")
}

// loadYAML is the documents in source, each warning the reader had noted on stderr.
func loadYAML(rt *Runtime, source string) ([]any, error) {
	text, err := readYAML(rt, source)
	if err != nil {
		return nil, err
	}
	parsed, err := yamlreader.Parse(text)
	if refused := errs.As(err); refused != nil && refused.Kind == errs.Input {
		prefix := ""
		if source != stdinSource {
			prefix = source + ": "
		}
		failure := errs.Inputf("%s%s", prefix, refused.Message)
		if refused.Hint != "" {
			failure = failure.WithHint("%s", refused.Hint)
		}
		return nil, failure
	}
	if err != nil {
		return nil, err
	}
	for _, note := range parsed.Notes {
		rt.Console.Warn("%s:%d:%d: %s", sourceLabel(source), note.Line, note.Column, note.Message)
	}
	return parsed.Documents, nil
}
