package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsonmerge"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The json commands: show JSON tidy or as YAML, get values out of it, check it, merge it.
//
// For JSON from anywhere: az rest, curl, a file, a folder of them. Each reads one
// document, or several one after another (JSON Lines, as OTLP logs and many APIs write
// them). --repair takes what people paste and tools half-write, and says what it changed;
// --expand unpacks JSON held in strings. The reading, repairing and checking are
// core/jsontext's, merging is core/jsonmerge's, and paths are core/fieldpaths', which the
// yaml commands share.

var changeColours = map[string]string{jsonmerge.Added: "green", jsonmerge.Changed: "yellow", jsonmerge.Removed: "red"}

// jsonSuffixes is what a folder's JSON files end in.
var jsonSuffixes = []string{".json"}

// jsonCommand is the json group: show, get, check and merge.
func jsonCommand(rt *Runtime) *cobra.Command {
	group := newGroup("json", "JSON from anywhere: show it tidy or as YAML, get values out of it, check it, merge it.")
	group.AddCommand(jsonShow(rt), jsonGet(rt), jsonCheck(rt), jsonMerge(rt))
	return group
}

// jsonReading is --repair and --expand: how JSON is read before anything is done with it.
type jsonReading struct {
	repair bool
	expand bool
}

func (r *jsonReading) add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.BoolVar(&r.repair, "repair", false, "Fix what people paste and tools half-write first: comments, trailing commas, "+
		"single quotes, unquoted keys, Python's True, False and None, NaN and Infinity (as null), and documents run together on "+
		"one line. Each fix is noted on stderr, with its line and column.")
	flags.BoolVar(&r.expand, "expand", false, "Unpack strings that hold JSON (a Logic App's definition, often) into what they "+
		"hold, however deep.")
}

// documentWriting is the options that say how a document is written: --sort-keys,
// --compact, --indent, the other format, and --colour or --no-colour.
type documentWriting struct {
	sortKeys bool
	compact  bool
	indent   int
	other    bool
	paint    Paint
}

// add gives cmd the options. other names the format written instead (yaml for the json
// commands, json for yaml's), and the words say what each option does there.
func (w *documentWriting) add(cmd *cobra.Command, other, otherHelp, sortHelp, compactHelp string) {
	flags := cmd.Flags()
	flags.BoolVar(&w.sortKeys, "sort-keys", false, sortHelp)
	flags.BoolVarP(&w.compact, "compact", "c", false, compactHelp)
	flags.IntVar(&w.indent, "indent", 2, "Spaces per level.")
	flags.BoolVar(&w.other, other, false, otherHelp)
	w.paint.Add(cmd)
}

func (w *documentWriting) addJSON(cmd *cobra.Command) {
	w.add(cmd, "yaml", "Write it as YAML instead.", "Sort object keys.", "One line per document, no spaces.")
}

// check is a usage error for an --indent out of range.
func (w *documentWriting) check() error {
	if w.indent < 0 || w.indent > 8 {
		return Usagef("--indent", "%d is not in the range 0<=x<=8", w.indent)
	}
	return nil
}

func (w *documentWriting) layout(asYAML bool) layout {
	return layout{sortKeys: w.sortKeys, compact: w.compact, indent: w.indent, yaml: asYAML, colour: w.paint.Asked()}
}

func jsonShow(rt *Runtime) *cobra.Command {
	var reading jsonReading
	var writing documentWriting
	command := &cobra.Command{
		Use:   "show [FILE]",
		Short: "Show JSON from stdin or a file tidy, in colour on a terminal, or as YAML.",
		Long: "Show JSON from stdin or a file tidy, in colour on a terminal, or as YAML.\n\n" +
			"For JSON from anywhere, e.g. az rest --url ... | " + brand.Command + " json show. It reads one document, or several " +
			"one after another, and shows them indented, with keys, strings, numbers and brackets coloured (brackets by how " +
			"deeply they nest). Piped on, it stays plain.\n\n" +
			"Pasted something that is nearly JSON? pbpaste | " + brand.Command + " json show --repair fixes it, and says what " +
			"it changed.\n\n" +
			"FILE: A JSON or JSON Lines file. Omit, or pass -, to read stdin.",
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
			if err := refuseCompactYAML(writing.other, writing.compact); err != nil {
				return err
			}
			source := stdinSource
			if len(args) == 1 {
				source = pathText(args[0])
			}
			found, err := loadJSON(rt, source, reading)
			if err != nil {
				return err
			}
			writeDocuments(rt, found, writing.layout(writing.other))
			return nil
		},
	}
	reading.add(command)
	writing.addJSON(command)
	return command
}

func jsonGet(rt *Runtime) *cobra.Command {
	common := &Common{}
	var reading jsonReading
	command := &cobra.Command{
		Use:   "get SOURCE PATH",
		Short: "Get values out of JSON, ready to pipe on.",
		Long: "Get values out of JSON, ready to pipe on.\n\n" +
			"From a file or stdin, each value comes out on its own: text as it is, with no quotes or escapes, and anything " +
			"else as JSON. So " + brand.Command + " json get rule.json query | " + brand.Command + " xdr hunt runs the query a " +
			"file holds. With --expand the path can reach inside JSON held in a string.\n\n" +
			"From a folder, or with -o, a table of each file, the path each value is at, and the value, e.g. " +
			brand.Command + " json get exports/ properties.state.\n\n" +
			"SOURCE: A JSON file, a folder (every .json file under it), or - for stdin.\n" +
			"PATH: What to get: alert.severity, items[0], items[-1] (the last), items[].name (each item's), " +
			`["key.with.dots"], or . for all of it.`,
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			load := func(file string) ([]any, error) { return loadJSON(rt, file, reading) }
			return getValues(rt, common, args[0], args[1], jsonSuffixes, load)
		},
	}
	reading.add(command)
	common.AddTable(command, "A table (FILE, PATH, VALUE) in this shape, instead of the values alone. Always a table for a folder.", true)
	return command
}

// getValues is get, for the json and yaml commands alike: the values path names in
// source, each on its own, or for a folder or with -o a table of them. A folder stands
// for its files ending in one of suffixes, and load reads one file's documents.
func getValues(rt *Runtime, common *Common, given, path string, suffixes []string, load func(string) ([]any, error)) error {
	output, err := common.Output(rt)
	if err != nil {
		return err
	}
	if err := unreadable("SOURCE", given); err != nil {
		return err
	}
	writePlainly(rt)
	source := pathText(given)
	steps, err := fieldpaths.Parse(path)
	if err != nil {
		return err
	}
	files, err := filesUnder([]string{source}, suffixes)
	if err != nil {
		return err
	}
	if isFolder(source) || common.Given() {
		return getTable(rt, files, steps, load, output)
	}
	documents, err := load(source)
	if err != nil {
		return err
	}
	found, err := matchesIn(documents, steps)
	if err != nil {
		return err
	}
	return printValues(rt, found, source)
}

func jsonCheck(rt *Runtime) *cobra.Command {
	common := &Common{}
	var strict bool
	command := &cobra.Command{
		Use:   "check FILES...",
		Short: "Check JSON for what stops it being JSON, and what its readers lose or refuse.",
		Long: "Check JSON for what stops it being JSON, and what its readers lose or refuse.\n\n" +
			"Errors: comments, trailing commas, single quotes, unquoted keys, Python's True, False and None, NaN and " +
			"Infinity, documents run together on one line, and anything else that is not JSON. All but the last, show " +
			"--repair fixes. Warnings: a key given twice (readers keep one, most often the last, and say nothing), keys that " +
			"differ only in case (PowerShell's ConvertFrom-Json refuses them), and a byte order mark (Python's json and Go's " +
			"encoding/json refuse it).\n\n" +
			"With --schema, each document of valid JSON is checked against a JSON Schema too, and each problem placed at the " +
			"key or value at fault: a key the schema does not have (naming the key meant, when one is close), a value it " +
			"does not allow, a key it needs. What the schema marks deprecated is a warning. A schema using what this cannot " +
			"check (a $ref to another file or a URL, unevaluatedProperties) is refused, naming it. --schema wdl checks a " +
			"Logic App's bare workflow definition against Logic Apps' own schema, corrected for what the runtime takes; " +
			"logicapp check --schema checks one exported with its parameters, or as an ARM resource, too.\n\n" +
			"Exits 3 on an error, or with --strict a warning, so a build step can gate on it, e.g. " + brand.Command +
			" json check rules/ --schema rule.schema.json --strict.\n\n" +
			"FILES: JSON files, folders (every .json file under each), or - for stdin.",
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
		paths, err := filesUnder(pathTexts(args), jsonSuffixes)
		if err != nil {
			return err
		}
		rules, err := readSchema(rt, *schema, cmd.Flags().Changed("schema"))
		if err != nil {
			return err
		}
		var found []fileNote
		fixable := 0
		for _, path := range paths {
			text, err := readJSON(rt, path)
			if err != nil {
				return err
			}
			notes := jsontext.Check(text, checkerOf(rules))
			found = append(found, notesOf(path, notes)...)
			for _, note := range notes {
				if _, fixed := jsontext.RepairableWords(note.Rule); fixed {
					fixable++
				}
			}
		}
		failures, warnings, err := checkTable(rt, found, len(paths), output, "")
		if err != nil {
			return err
		}
		if fixable > 0 {
			rt.Console.Note("%s fixes %d of the errors", brand.Suggest("json show --repair"), fixable)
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

// jsonMerging is merge's own options.
type jsonMerging struct {
	patch   bool
	lists   string
	strict  bool
	changes bool
}

func jsonMerge(rt *Runtime) *cobra.Command {
	common := &Common{}
	merging := jsonMerging{lists: "replace"}
	var reading jsonReading
	var writing documentWriting
	command := &cobra.Command{
		Use:   "merge FILE...",
		Short: "Merge JSON files into one: a base, and each file after it laid over it.",
		Long: "Merge JSON files into one: a base, and each file after it laid over it.\n\n" +
			"A deep merge by default: objects merge key by key, all the way down, and anything else the later file has wins, a " +
			"list whole unless --lists says otherwise. With --patch it is a merge patch (RFC 7396), where null deletes a key. " +
			"Keys keep the base's order, and new ones follow. " + brand.Command + " json merge rule.json prod.json --strict lays " +
			"a tenant's settings over a shared rule, and refuses a key the rule has not got, such as a misspelt one.\n\n" +
			"FILE...: JSON files in the order they apply: the first is the base, and each after it is laid over what came " +
			"before. - reads stdin. A file of several documents gives each in turn.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := writing.check(); err != nil {
				return err
			}
			writing.paint.Root(rt, cmd)
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := unreadable("FILE...", args...); err != nil {
				return err
			}
			writePlainly(rt)
			return mergeJSON(rt, pathTexts(args), &merging, reading, &writing, output, common.Given())
		},
	}
	flags := command.Flags()
	flags.BoolVar(&merging.patch, "patch", false, "Merge as a merge patch (RFC 7396), the PATCH body of Azure's REST guidelines "+
		"and kubectl patch --type merge: null deletes a key, and a list is always replaced.")
	flags.Var(namedText{&merging.lists, "MODE"}, "lists", "What a list laid over a list does: replace it (the default), append its "+
		"items, add the unique ones not already there, or by-key=FIELD to merge items whose FIELD matches (by-key=name) and add "+
		"the rest. Not with --patch.")
	flags.BoolVar(&merging.strict, "strict", false, "Refuse, and exit 3, if a file adds a key nothing before it had, or deletes one "+
		"that is not there: a misspelt key otherwise adds itself, and the change it meant never happens.")
	flags.BoolVar(&merging.changes, "changes", false, "List what each file added, changed and removed, instead of the result.")
	reading.add(command)
	writing.addJSON(command)
	common.AddTable(command, "The changes in this shape, with --changes (a table by default).", true)
	return command
}

// mergeJSON merges files and writes the result, or with --changes what each file did;
// shaped says -o was given.
func mergeJSON(rt *Runtime, files []string, merging *jsonMerging, reading jsonReading, writing *documentWriting,
	output render.Output, shaped bool) error {
	lists, err := jsonmerge.ParseLists(merging.lists)
	if err != nil {
		return err
	}
	if err := refuseCompactYAML(writing.other, writing.compact); err != nil {
		return err
	}
	if shaped && !merging.changes {
		return errs.Inputf("-o shapes the changes, so it needs --changes").WithHint("the merged document is JSON, or YAML with --yaml")
	}
	given, labels, err := documentsToMerge(rt, files, reading)
	if err != nil {
		return err
	}
	merged, err := jsonmerge.Merge(given, jsonmerge.Options{Patch: merging.patch, Lists: lists, Strict: merging.strict})
	var refused *jsonmerge.StrictMergeError
	if errors.As(err, &refused) {
		return refuseUnknown(rt, refused.Unknown, labels)
	}
	if err != nil {
		return err
	}
	if merging.changes {
		return showChanges(rt, merged.Changes, labels, output)
	}
	writeDocuments(rt, []any{merged.Document}, writing.layout(writing.other))
	return nil
}

// Reading -------------------------------------------------------------------------------

// readJSON is the text of a file (any byte order mark kept, for check), or of stdin for -.
func readJSON(rt *Runtime, source string) (string, error) {
	return readSource(rt, source, "JSON", "pipe some in, e.g. az rest --url ... | "+brand.Command+" json show")
}

// loadJSON is the documents in source, repaired and expanded as asked, each change noted.
func loadJSON(rt *Runtime, source string, reading jsonReading) ([]any, error) {
	text, err := readJSON(rt, source)
	if err != nil {
		return nil, err
	}
	parsed, err := jsontext.Parse(text, reading.repair)
	if refused := jsontext.AsNotJSON(err); refused != nil {
		prefix := ""
		if source != stdinSource {
			prefix = source + ": "
		}
		failure := errs.Inputf("%s%s", prefix, refused.Error())
		if hint := repairHint(refused, source); hint != "" {
			failure = failure.WithHint("%s", hint)
		}
		return nil, failure
	}
	if err != nil {
		return nil, err
	}
	for _, note := range parsed.Notes {
		where := fmt.Sprintf("%s:%d:%d", sourceLabel(source), note.Line, note.Column)
		if note.Severity == "fixed" {
			rt.Console.Note("%s: %s", where, note.Message)
		} else {
			rt.Console.Warn("%s: %s", where, note.Message)
		}
	}
	if !reading.expand {
		return parsed.Documents, nil
	}
	expanded, count := jsontext.Expand(parsed.Documents)
	if count > 0 {
		rt.Console.Note("%s: expanded %d string(s) holding JSON", sourceLabel(source), count)
	}
	documents, _ := expanded.([]any)
	return documents, nil
}

// repairHint says whether --repair would make JSON of the text, or "" when it fixes
// nothing that is wrong with it.
func repairHint(refused *jsontext.NotJSONError, source string) string {
	if len(refused.Repairable) == 0 {
		return ""
	}
	kinds := make([]string, len(refused.Repairable))
	for index, rule := range refused.Repairable {
		kinds[index], _ = jsontext.RepairableWords(rule)
	}
	fixes := "--repair fixes " + strings.Join(kinds, ", ")
	if refused.Complete {
		return fixes + ", and notes each fix"
	}
	return fixes + ", but more than that is wrong: " + brand.Suggest("json check "+source) + " lists it all"
}

func refuseCompactYAML(asYAML, compact bool) error {
	if asYAML && compact {
		return errs.Inputf("--compact is for JSON; YAML has no one-line form here")
	}
	return nil
}

// Merging -------------------------------------------------------------------------------

// documentsToMerge is every document in files, in order, and what to call each: its
// file, and which document of that file when it holds several.
func documentsToMerge(rt *Runtime, files []string, reading jsonReading) (gathered []any, labels []string, err error) {
	if err := refuseMergeSources(files); err != nil {
		return nil, nil, err
	}
	for _, file := range files {
		found, err := loadJSON(rt, file, reading)
		if err != nil {
			return nil, nil, err
		}
		gathered = append(gathered, found...)
		for number := range found {
			label := sourceLabel(file)
			if len(found) != 1 {
				label = fmt.Sprintf("%s (document %d)", label, number+1)
			}
			labels = append(labels, label)
		}
	}
	return gathered, labels, nil
}

func refuseMergeSources(files []string) error {
	stdins := 0
	for _, file := range files {
		if file == stdinSource {
			stdins++
		}
	}
	if stdins > 1 {
		return errs.Inputf("stdin can be read only once").WithHint("give - once, and files for the rest")
	}
	for _, file := range files {
		if isFolder(file) {
			return errs.Inputf("%s is a folder: merge takes files, in the order they apply", file).
				WithHint("name them, e.g. %s", brand.Suggest("json merge base.json overlays/*.json"))
		}
	}
	return nil
}

// refuseUnknown names each key --strict refused, with the file that has it, and exits 3.
func refuseUnknown(rt *Runtime, unknown []jsonmerge.Change, labels []string) error {
	for _, change := range unknown {
		if change.Kind == jsonmerge.Removed {
			rt.Console.Error(fmt.Sprintf("%s: deletes %s, which is not there", labels[change.Document-1], change.Path), "")
		} else {
			rt.Console.Error(fmt.Sprintf("%s: adds %s, which nothing before had", labels[change.Document-1], change.Path), "")
		}
	}
	rt.Console.Note("check each for spelling, or leave out --strict to let them in")
	return Attention
}

// showChanges writes what each document changed, and how many changes of each kind.
func showChanges(rt *Runtime, changes []jsonmerge.Change, labels []string, output render.Output) error {
	rows := make([][]render.Cell, len(changes))
	records := make([]any, len(changes))
	counts := map[string]int{}
	for index, change := range changes {
		before, after, file := "", "", labels[change.Document-1]
		if change.Kind != jsonmerge.Added {
			before = valueText(change.Before, false)
		}
		if change.Kind != jsonmerge.Removed {
			after = valueText(change.After, false)
		}
		rows[index] = []render.Cell{render.Plain(change.Path), render.Coloured(change.Kind, changeColours[change.Kind]),
			render.Plain(before), render.Plain(after), render.Plain(file)}
		records[index] = yamltext.Ordered{{Key: "change", Value: change.Kind}, {Key: "file", Value: file},
			{Key: "from", Value: change.Before}, {Key: "path", Value: change.Path}, {Key: "to", Value: change.After}}
		counts[change.Kind]++
	}
	if err := emitDocuments(rt, output, []string{"PATH", "CHANGE", "FROM", "TO", "FILE"}, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d added, %d changed, %d removed", counts[jsonmerge.Added], counts[jsonmerge.Changed], counts[jsonmerge.Removed])
	return nil
}
