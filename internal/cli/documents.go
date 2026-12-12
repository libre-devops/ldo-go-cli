package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// What the json and yaml commands share: reading a file or stdin, finding files under a
// folder, writing documents as JSON or YAML, getting values out of them by path, and
// listing what a check found.
//
// Each command reads its own format (core/jsontext, core/yamlreader) into the same plain
// values, so everything after the reading is here, and both behave alike. It is the
// Python ldo's cli.documents, function for function.

// stdinSource is the source that stands for stdin.
const stdinSource = "-"

var noteSeverityColours = map[string]string{"error": "red", "warning": "yellow"}

// nonFiniteHint is what to do about an infinity or NaN: JSON has neither, so a YAML value
// holding one cannot be written as JSON.
var nonFiniteHint = "YAML can hold it: " + brand.Suggest("yaml show") + " writes it as YAML"

// Paths ---------------------------------------------------------------------------------

// pathText is a path as the Python's pathlib writes one, which is how every message and
// table names a file: nothing doubled, no ./ in front and no / behind, so ./rules//a.json
// is rules/a.json. A .. stays, as it may cross a link.
func pathText(path string) string {
	separator := string(filepath.Separator)
	if filepath.Separator != '/' {
		path = strings.ReplaceAll(path, "/", separator)
	}
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	root := ""
	if strings.HasPrefix(rest, separator) {
		root = separator
		// POSIX keeps exactly two slashes in front apart from one, and pathlib with it.
		if separator == "/" && strings.HasPrefix(rest, "//") && !strings.HasPrefix(rest, "///") {
			root = "//"
		}
	}
	var parts []string
	for _, part := range strings.Split(rest, separator) {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	if text := volume + root + strings.Join(parts, separator); text != "" {
		return text
	}
	return "."
}

// pathTexts is each path as pathText writes it.
func pathTexts(paths []string) []string {
	texts := make([]string, len(paths))
	for index, path := range paths {
		texts[index] = pathText(path)
	}
	return texts
}

// pathInside is the path of name inside folder, as pathlib joins the two.
func pathInside(folder, name string) string {
	separator := string(filepath.Separator)
	switch {
	case folder == ".":
		return name
	case strings.HasSuffix(folder, separator):
		return folder + name
	}
	return folder + separator + name
}

// pathSuffix is a file name's suffix as pathlib has it: from its last dot, unless that
// dot starts or ends the name (.json has none, and nor has a.).
func pathSuffix(name string) string {
	dot := strings.LastIndex(name, ".")
	if dot <= 0 || dot == len(name)-1 {
		return ""
	}
	return name[dot:]
}

// isFolder reports whether path is a folder, or a link to one.
func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// unreadable is a usage error when a file or folder named as an argument is there and
// cannot be read, as the Python's Path arguments refuse one before the command runs; one
// that is not there is the command's own to report. name is the argument's.
func unreadable(name string, paths ...string) error {
	return pathOption(name, "path", paths...)
}

// pathOption is unreadable for an option that takes only a file or only a folder, which
// the Python's Path options refuse the other for too. label is what it takes, as the
// Python's message names it: file, dir, or path for either.
func pathOption(name, label string, paths ...string) error {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		switch {
		case label == "dir" && info.Mode().IsRegular():
			return Usagef(name, "dir %s is a file.", util.PythonRepr(path))
		case label == "file" && info.IsDir():
			return Usagef(name, "file %s is a directory.", util.PythonRepr(path))
		}
		// Only a file or a folder is opened to see: a pipe would wait for its writer.
		if !(info.Mode().IsRegular() || info.IsDir()) {
			continue
		}
		file, err := os.Open(path)
		if errors.Is(err, fs.ErrPermission) {
			return Usagef(name, "%s %s is not readable.", label, util.PythonRepr(path))
		}
		if err == nil {
			_ = file.Close()
		}
	}
	return nil
}

// Reading -------------------------------------------------------------------------------

// readSource is the text of a file (any byte order mark kept, for check), or of stdin
// for -. what names the format, and hint says how to pipe some in, for a terminal.
func readSource(rt *Runtime, source, what, hint string) (string, error) {
	if source == stdinSource {
		if rt.StdinIsTerminal {
			return "", errs.Inputf("no %s to read", what).WithHint("%s", hint)
		}
		return readStdin(rt)
	}
	data, err := os.ReadFile(source)
	if errors.Is(err, fs.ErrNotExist) {
		return "", errs.Inputf("no such file: %s", source)
	}
	if err != nil {
		return "", errs.Inputf("cannot read %s: %s", source, osFault(err, source))
	}
	if fault := utf8Fault(data); fault != "" {
		return "", errs.Inputf("cannot read %s: %s", source, fault)
	}
	return string(data), nil
}

// readStdin is everything on stdin, as it came: no line break is taken off its end, as a
// YAML block may end in several that count.
func readStdin(rt *Runtime) (string, error) {
	if rt.Stdin == nil {
		return "", nil
	}
	data, err := io.ReadAll(rt.Stdin)
	if err != nil {
		return "", errs.Inputf("cannot read stdin: %v", err)
	}
	if fault := utf8Fault(data); fault != "" {
		return "", errs.Inputf("cannot read stdin: %s", fault)
	}
	return string(data), nil
}

// osFault is why the operating system would not read path, as Python words an OSError:
// [Errno 21] Is a directory: 'rules'.
func osFault(err error, path string) string {
	var number syscall.Errno
	if !errors.As(err, &number) {
		var held *fs.PathError
		if errors.As(err, &held) {
			return held.Err.Error()
		}
		return err.Error()
	}
	// Go has the C library's words with their first letter lowered.
	reason := []rune(number.Error())
	if len(reason) > 0 {
		reason[0] = unicode.ToUpper(reason[0])
	}
	return fmt.Sprintf("[Errno %d] %s: %s", int(number), string(reason), util.PythonRepr(path))
}

// utf8Fault is why data is not UTF-8, in the words Python's decoder has for it ('utf-8'
// codec can't decode byte 0xff in position 7: invalid start byte), or "" when it is.
func utf8Fault(data []byte) string {
	if utf8.Valid(data) {
		return ""
	}
	for index := 0; index < len(data); {
		size, reason := utf8Step(data[index:])
		if reason == "" {
			index += size
			continue
		}
		if size == 1 {
			return fmt.Sprintf("'utf-8' codec can't decode byte 0x%02x in position %d: %s", data[index], index, reason)
		}
		return fmt.Sprintf("'utf-8' codec can't decode bytes in position %d-%d: %s", index, index+size-1, reason)
	}
	return ""
}

// The three ways Python's decoder says bytes are not UTF-8.
const (
	utf8BadStart = "invalid start byte"
	utf8BadNext  = "invalid continuation byte"
	utf8CutShort = "unexpected end of data"
)

// utf8Step reads the character rest starts with, as CPython's decoder does: its length
// in bytes, or how many bytes are at fault and why.
func utf8Step(rest []byte) (size int, reason string) {
	first := rest[0]
	follows := func(at int) bool { return rest[at]&0xC0 == 0x80 }
	switch {
	case first < 0x80:
		return 1, ""
	case first < 0xC2 || first > 0xF4:
		return 1, utf8BadStart
	case first < 0xE0:
		if len(rest) < 2 {
			return len(rest), utf8CutShort
		}
		if !follows(1) {
			return 1, utf8BadNext
		}
		return 2, ""
	}
	// Three bytes or four: the second is checked for an overlong form, a surrogate or a
	// number past the last one before the bytes are counted, so a wrong one is said to be
	// wrong even where the text ends early.
	length := 3
	if first >= 0xF0 {
		length = 4
	}
	if len(rest) < 2 {
		return len(rest), utf8CutShort
	}
	second := rest[1]
	if !follows(1) || (first == 0xE0 && second < 0xA0) || (first == 0xED && second >= 0xA0) ||
		(first == 0xF0 && second < 0x90) || (first == 0xF4 && second >= 0x90) {
		return 1, utf8BadNext
	}
	for at := 2; at < length; at++ {
		if len(rest) <= at {
			return len(rest), utf8CutShort
		}
		if !follows(at) {
			return at, utf8BadNext
		}
	}
	return length, ""
}

// readSchema is the JSON Schema --schema names: a file, or wdl for Logic Apps' own schema
// of a workflow definition, corrected; nil when the option was not given.
func readSchema(rt *Runtime, source string, given bool) (*jsonschema.Schema, error) {
	if !given {
		return nil, nil
	}
	if source == "wdl" {
		return wdlSchema()
	}
	path := pathText(source)
	text, err := readSource(rt, path, "a JSON Schema", "name the schema's file, e.g. --schema rule.schema.json")
	if err != nil {
		return nil, err
	}
	return jsonschema.FromText(text, sourceLabel(path))
}

// checkerOf is schema as jsontext.Check takes one: nothing at all when there is none,
// as a nil schema inside an interface is not a nil interface.
func checkerOf(schema *jsonschema.Schema) jsontext.Checker {
	if schema == nil {
		return nil
	}
	return schema
}

// filesUnder is each source, with a folder standing for every file under it ending in
// one of suffixes (".json", or ".yaml" and ".yml"), in order.
func filesUnder(sources, suffixes []string) ([]string, error) {
	var found []string
	for _, source := range sources {
		if !isFolder(source) {
			found = append(found, source)
			continue
		}
		inside := filesInside(source, suffixes)
		if len(inside) == 0 {
			return nil, errs.Inputf("no %s files under %s", strings.Join(suffixes, " or "), source)
		}
		found = append(found, inside...)
	}
	return found, nil
}

// insideFile is a file found under a folder: its path, and the names from the folder
// down to it, which is what files are put in order by.
type insideFile struct {
	path  string
	names []string
}

// filesInside is every file under folder, however deep, ending in one of suffixes, in
// the order pathlib sorts paths: name by name, so a/b.json comes before a-b/c.json.
func filesInside(folder string, suffixes []string) []string {
	var found []insideFile
	gatherFiles(folder, nil, suffixes, &found)
	slices.SortFunc(found, func(a, b insideFile) int { return slices.Compare(a.names, b.names) })
	paths := make([]string, len(found))
	for index, file := range found {
		paths[index] = file.path
	}
	return paths
}

// gatherFiles adds the files under folder, which is names below where the search began.
// A link to a folder is not followed, and a folder that cannot be listed is passed over,
// as pathlib's rglob does both.
func gatherFiles(folder string, names, suffixes []string, found *[]insideFile) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := pathInside(folder, entry.Name())
		below := append(slices.Clone(names), entry.Name())
		if entry.IsDir() {
			gatherFiles(path, below, suffixes, found)
			continue
		}
		if !slices.Contains(suffixes, pathSuffix(entry.Name())) {
			continue
		}
		// A link to a file is a file.
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			*found = append(*found, insideFile{path: path, names: below})
		}
	}
}

// sourceLabel is what to call a source in a message or a table: its path, or stdin for -.
func sourceLabel(source string) string {
	if source == stdinSource {
		return "stdin"
	}
	return source
}

// Writing -------------------------------------------------------------------------------

// clickColour is what click, which writes for the Python, takes for a colour code.
var clickColour = regexp.MustCompile("\x1b\\[[;?0-9]*[a-zA-Z]")

// uncoloured drops colour codes from what is written through it.
type uncoloured struct{ to io.Writer }

func (u uncoloured) Write(data []byte) (int, error) {
	if _, err := u.to.Write(clickColour.ReplaceAll(data, nil)); err != nil {
		return 0, err
	}
	return len(data), nil
}

// writePlainly has the console drop colour codes from all it writes from here on, where
// it is not colouring: stdout and stderr each. The Python writes through click, which
// does so, and it shows when a value holds codes of its own: a log line got with json
// get comes out in colour on a terminal, and clean in a pipe or a file.
func writePlainly(rt *Runtime) {
	console := rt.Console
	if _, done := console.Out.(uncoloured); !done && !console.ColourOut() {
		console.Out = uncoloured{console.Out}
	}
	if _, done := console.Err.(uncoloured); !done && !console.ColourErr() {
		console.Err = uncoloured{console.Err}
	}
}

// stdoutAsItIs is stdout without writePlainly's filter, for what is coloured because
// --colour asked, whatever stdout is.
func stdoutAsItIs(rt *Runtime) io.Writer {
	if filtered, ok := rt.Console.Out.(uncoloured); ok {
		return filtered.to
	}
	return rt.Console.Out
}

// stderrAsItIs is stderr without writePlainly's filter, for what is coloured by where it
// goes alone, whatever the run was told.
func stderrAsItIs(rt *Runtime) io.Writer {
	if filtered, ok := rt.Console.Err.(uncoloured); ok {
		return filtered.to
	}
	return rt.Console.Err
}

// layout is how documents are written: as YAML or JSON, indented or compact, keys sorted
// or as they came, in colour or plain (nil: on a terminal).
type layout struct {
	sortKeys bool
	compact  bool
	indent   int
	yaml     bool
	colour   *bool
}

// writeDocuments writes documents to stdout as how says, YAML's separated by ---.
func writeDocuments(rt *Runtime, documents []any, how layout) {
	if how.sortKeys {
		sorted := make([]any, len(documents))
		for index, document := range documents {
			sorted[index] = keysSorted(document)
		}
		documents = sorted
	}
	painted := rt.Console.ColourOut()
	out := rt.Console.Out
	if how.colour != nil {
		painted = *how.colour
	}
	if painted {
		out = stdoutAsItIs(rt)
	}
	if how.yaml {
		writeYAML(out, documents, how.indent, painted)
		return
	}
	for _, document := range documents {
		fmt.Fprintln(out, jsonLaidOut(document, how.indent, how.compact, painted))
	}
}

func writeYAML(out io.Writer, documents []any, indent int, painted bool) {
	// YAML's colours are JSON's: keys, strings, numbers, booleans, null.
	var paint yamltext.Paint
	separator := "---"
	if painted {
		paint = colour.Paint
		separator = colour.Style(separator, nil, false, true)
	}
	if indent == 0 {
		indent = 2
	}
	for number, document := range documents {
		if number > 0 {
			fmt.Fprintln(out, separator)
		}
		_, _ = io.WriteString(out, yamltext.Dumps(document, indent, paint))
	}
}

// jsonLaidOut is document as JSON: on one line with no spaces when compact, else
// indented by indent spaces, and painted in colour, brackets by how deeply they nest.
func jsonLaidOut(document any, indent int, compact, painted bool) string {
	opts := jsontext.Options{Indent: indent, Lines: !compact, Compact: compact}
	if painted {
		opts.Paint = colour.Paint
		opts.Bracket = func(depth int, text string) string {
			return colour.Style(text, colour.Rainbow[depth%len(colour.Rainbow)], true, false)
		}
	}
	return jsontext.Write(document, opts)
}

// keysSorted is held with every object's keys sorted, all the way down.
func keysSorted(held any) any {
	switch v := held.(type) {
	case yamltext.Ordered:
		sorted := make(yamltext.Ordered, len(v))
		for index, pair := range v {
			sorted[index] = yamltext.Pair{Key: pair.Key, Value: keysSorted(pair.Value)}
		}
		slices.SortStableFunc(sorted, func(a, b yamltext.Pair) int { return strings.Compare(a.Key, b.Key) })
		return sorted
	case []any:
		items := make([]any, len(v))
		for index, item := range v {
			items[index] = keysSorted(item)
		}
		return items
	}
	return held
}

// refuseNonFinite refuses held for JSON if it holds an infinity or NaN, which YAML can
// and JSON cannot, naming where in source; path is where held itself is.
func refuseNonFinite(held any, source, path, hint string) error {
	if path == "." {
		path = ""
	}
	at, number, found := nonFinite(held, path)
	if !found {
		return nil
	}
	if at == "" {
		at = "."
	}
	return errs.Inputf("%s: %s at %s, and JSON has no infinity or NaN", source, valueText(number, false), at).WithHint("%s", hint)
}

// placed is a value waiting to be looked at, and the step that led to it from the value
// it is inside: a path is written out only for the one that is found.
type placed struct {
	held   any
	inside *placed
	key    string
	index  int
	keyed  bool
}

func (p *placed) path(top string) string {
	switch {
	case p.inside == nil:
		return top
	case p.keyed:
		return fieldpaths.KeyPath(p.inside.path(top), p.key)
	}
	return p.inside.path(top) + "[" + strconv.Itoa(p.index) + "]"
}

// nonFinite is the first infinity or NaN in held, and its path, looked for without
// recursion, as a document can be nested deep.
func nonFinite(held any, path string) (string, float64, bool) {
	waiting := []*placed{{held: held}}
	for len(waiting) > 0 {
		current := waiting[len(waiting)-1]
		waiting = waiting[:len(waiting)-1]
		switch v := current.held.(type) {
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return current.path(path), v, true
			}
		case yamltext.Ordered:
			// The last goes on first, so the first is looked at first.
			for index := len(v) - 1; index >= 0; index-- {
				waiting = append(waiting, &placed{held: v[index].Value, inside: current, key: v[index].Key, keyed: true})
			}
		case []any:
			for index := len(v) - 1; index >= 0; index-- {
				waiting = append(waiting, &placed{held: v[index], inside: current, index: index})
			}
		}
	}
	return "", 0, false
}

// Getting -------------------------------------------------------------------------------

// matchesIn is what steps reach in each document. Nothing in one of several documents is
// passed over; nothing in any is an error.
func matchesIn(documents []any, steps []fieldpaths.Step) ([]fieldpaths.Match, error) {
	var found []fieldpaths.Match
	var missing error
	for _, document := range documents {
		matches, err := fieldpaths.Resolve(document, steps)
		switch {
		case err == nil:
			found = append(found, matches...)
		case !errs.Is(err, errs.NotFound):
			return nil, err
		case missing == nil:
			missing = err
		}
	}
	if len(found) == 0 && missing != nil {
		return nil, missing
	}
	return found, nil
}

// valueText is a value as get gives it: text as it is, with no quotes or escapes; an
// infinity or NaN as YAML writes it (.inf, .nan), as JSON has neither; and anything else
// as JSON, on one line unless indented.
func valueText(held any, indented bool) string {
	switch v := held.(type) {
	case string:
		return v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return strings.TrimRight(yamltext.Dumps(v, 2, nil), "\n")
		}
	}
	return jsontext.Write(held, jsontext.Options{Indent: 2, Lines: indented})
}

// printValues writes each value on its own, ready to pipe on: one alone indented, several
// a line each.
func printValues(rt *Runtime, found []fieldpaths.Match, source string) error {
	alone := len(found) == 1
	for _, match := range found {
		if !value.IsFloat(match.Value) {
			if err := refuseNonFinite(match.Value, sourceLabel(source), match.Path, nonFiniteHint); err != nil {
				return err
			}
		}
		rt.Console.Println(valueText(match.Value, alone))
	}
	return nil
}

// fileMatch is a value a path found, and the file it was found in.
type fileMatch struct {
	file  string
	match fieldpaths.Match
}

// getTable writes a table of each file, the path each value is at in it, and the value:
// what get gives for a folder, or with -o. load reads one file's documents.
func getTable(rt *Runtime, files []string, steps []fieldpaths.Step, load func(string) ([]any, error), output render.Output) error {
	var rows []fileMatch
	var without []string
	for _, file := range files {
		documents, err := load(file)
		if err != nil {
			return err
		}
		found, err := matchesIn(documents, steps)
		if errs.Is(err, errs.NotFound) {
			without = append(without, sourceLabel(file))
			continue
		}
		if err != nil {
			return err
		}
		for _, match := range found {
			rows = append(rows, fileMatch{file: sourceLabel(file), match: match})
		}
	}
	where := fieldpaths.Display(steps)
	if len(rows) == 0 {
		return errs.NotFoundf("nothing at %s in %d file(s)", where, len(files))
	}
	cells := make([][]render.Cell, len(rows))
	records := make([]any, len(rows))
	for index, row := range rows {
		// A lone infinity has a cell of its own (.inf), but no place in JSON.
		if output == render.JSON || !value.IsFloat(row.match.Value) {
			if err := refuseNonFinite(row.match.Value, row.file, row.match.Path, nonFiniteHint); err != nil {
				return err
			}
		}
		cells[index] = render.Cells(row.file, row.match.Path, valueText(row.match.Value, false))
		records[index] = yamltext.Ordered{{Key: "file", Value: row.file}, {Key: "path", Value: row.match.Path},
			{Key: "value", Value: row.match.Value}}
	}
	if err := emitDocuments(rt, output, []string{"FILE", "PATH", "VALUE"}, cells, records); err != nil {
		return err
	}
	if len(without) > 0 {
		rt.Console.Note("nothing at %s in %d file(s): %s", where, len(without), strings.Join(without, ", "))
	}
	return nil
}

// emitDocuments is Emit for records that hold a document's own values (each an object
// with its keys in order): as JSON those are written as the document has them, an
// object's keys in its own order and 1.0 not 1, which encoding/json would not keep.
func emitDocuments(rt *Runtime, output render.Output, headers []string, rows [][]render.Cell, records []any) error {
	if output != render.JSON {
		return rt.Console.Emit(output, headers, rows, nil)
	}
	rt.Console.EmitJSONText(jsonLaidOut(records, 2, false, rt.Console.ColourOut()))
	return nil
}

// Checking ------------------------------------------------------------------------------

// fileNote is something a check found, and the file it was found in.
type fileNote struct {
	file string
	note jsontext.Note
}

// notesOf is notes as found in file.
func notesOf(file string, notes []jsontext.Note) []fileNote {
	found := make([]fileNote, len(notes))
	for index, note := range notes {
		found[index] = fileNote{file: file, note: note}
	}
	return found
}

// checkTable writes what a check found in files files: each note as a row of FILE, LINE,
// COLUMN, SEVERITY, RULE and MESSAGE, and the count on stderr, which counted (such as
// "12 rule file(s), 3 continuous") words instead of the files. It gives the errors and
// the warnings.
func checkTable(rt *Runtime, found []fileNote, files int, output render.Output, counted string) (errors, warnings int, err error) {
	rows := make([][]render.Cell, len(found))
	records := make([]any, len(found))
	for index, item := range found {
		note, name := item.note, sourceLabel(item.file)
		rows[index] = []render.Cell{render.Plain(name), render.Plain(strconv.Itoa(note.Line)), render.Plain(strconv.Itoa(note.Column)),
			render.Coloured(note.Severity, noteSeverityColours[note.Severity]), render.Plain(note.Rule), render.Plain(note.Message)}
		records[index] = map[string]any{"file": name, "line": note.Line, "column": note.Column, "severity": note.Severity,
			"rule": note.Rule, "message": note.Message}
		if note.Severity == "error" {
			errors++
		}
	}
	if err := rt.Console.Emit(output, []string{"FILE", "LINE", "COLUMN", "SEVERITY", "RULE", "MESSAGE"}, rows, records); err != nil {
		return 0, 0, err
	}
	warnings = len(found) - errors
	if counted == "" {
		counted = fmt.Sprintf("%d file(s)", files)
	}
	rt.Console.Note("%s: %d error(s), %d warning(s)", counted, errors, warnings)
	return errors, warnings, nil
}
