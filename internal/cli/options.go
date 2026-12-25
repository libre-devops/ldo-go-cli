package cli

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/inputs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/rowfilters"
	"github.com/libre-devops/ldo-go-cli/internal/core/sorting"
	"github.com/libre-devops/ldo-go-cli/internal/core/timewindow"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Common is the options every data command takes: -o, -p, and for a list, --sort and
// --unique.
type Common struct {
	output  string
	Profile string
	sorts   []string
	unique  []string
	list    bool
	// given says whether -o was given, where it has no default.
	given func() bool
}

// outputHelp is what -o says on a command that always writes a table or records.
const outputHelp = "table for people, json for scripts, csv for spreadsheets, " +
	"tsv for shell pipelines (no header, as az -o tsv), html for a page to open or share."

// AddOutput gives cmd -o and -p. A list command also gets --sort and --unique.
func (c *Common) AddOutput(cmd *cobra.Command, list bool) {
	flags := cmd.Flags()
	flags.StringVarP(&c.output, "output", "o", "table", outputHelp)
	flags.StringVarP(&c.Profile, "profile", "p", "", "Profile from the config file. Default: $"+brand.ProfileEnv+
		", else default_profile, else the az active account.")
	c.list = list
	if list {
		c.addArrange(cmd)
	}
}

// AddShape gives cmd -o alone: for one record, which no profile has a part in.
func (c *Common) AddShape(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&c.output, "output", "o", string(render.Table), outputHelp)
}

// AddTable gives cmd -o, --sort and --unique and no -p: for a command that reads files,
// which no profile has a part in. help is what -o says, and the common words when empty.
// With optional, -o has no default: the command writes something else without it
// (Given), and a table once Output is asked for.
func (c *Common) AddTable(cmd *cobra.Command, help string, optional bool) {
	fallback := string(render.Table)
	if optional {
		fallback = ""
		c.given = func() bool { return cmd.Flags().Changed("output") }
	}
	if help == "" {
		help = outputHelp
	}
	cmd.Flags().StringVarP(&c.output, "output", "o", fallback, help)
	c.list = true
	c.addArrange(cmd)
}

// Given reports whether -o was given, on a command where it has no default.
func (c *Common) Given() bool { return c.given != nil && c.given() }

func (c *Common) addArrange(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringArrayVar(&c.sorts, "sort", nil, "Sort the rows by a column, named as in the table; add :desc to "+
		"reverse it. Repeat it to sort by more, most significant first. Numbers, versions, severities and dates "+
		"sort as such. Table, CSV and TSV.")
	flags.StringArrayVar(&c.unique, "unique", nil, "Keep only the first row for each value of a column, ignoring "+
		"case; repeat it for each combination of several. After --sort, so sorting newest first keeps the newest.")
}

// AddProfile gives cmd -p alone, for a command with no data to shape.
func (c *Common) AddProfile(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&c.Profile, "profile", "p", "", "Profile from the config file. Default: $"+brand.ProfileEnv+
		", else default_profile, else the az active account.")
}

// Output is the -o shape, with --sort and --unique set on the console: a usage error
// for a shape or sort there is not.
func (c *Common) Output(rt *Runtime) (render.Output, error) {
	output := render.Table
	if c.given == nil || c.given() {
		parsed, err := render.ParseOutput(c.output)
		// A shape is named in lower case, as the Python ldo names it: -o JSON is not one.
		if err != nil || string(parsed) != c.output {
			return "", Usagef("--output", "%q is not one of table, json, csv, tsv, html", c.output)
		}
		output = parsed
	}
	rt.Console.Sort, rt.Console.Unique = nil, nil
	for _, spec := range c.sorts {
		name, descending, err := sorting.ParseSort(spec)
		if err != nil {
			return "", Usagef("--sort", "cannot sort by %q; use a column name, with :desc to reverse it", spec)
		}
		rt.Console.Sort = append(rt.Console.Sort, render.Order{Column: name, Descending: descending})
	}
	rt.Console.Unique = append(rt.Console.Unique, c.unique...)
	return output, nil
}

// Duration reads a duration option (15m, 2h, 7d), reporting a bad one as usage.
func Duration(option, value string) (time.Duration, error) {
	span, err := util.ParseDuration(value)
	if err != nil {
		return 0, Usagef(option, "%s", strings.TrimPrefix(err.Error(), "cannot read the duration "))
	}
	return span, nil
}

// NameFlags are how a command that takes a list of names reads them: arguments, - for
// stdin, and -f FILE with --column, --sheet and --where.
type NameFlags struct {
	file   string
	column string
	sheet  string
	where  []string
}

// Add gives cmd -f, --column, --sheet and --where.
func (n *NameFlags) Add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVarP(&n.file, "from-file", "f", "", "Read names from a file: one per line, or a column of a CSV or "+
		"Excel workbook (.xlsx, .xlsm, .xltx, .xltm; see --column and --sheet).")
	flags.StringVar(&n.column, "column", "", "Column holding the names, matched by header. Title rows above it are skipped.")
	flags.StringVar(&n.sheet, "sheet", "", "Workbook sheet (tab) to read. Default: the one visible sheet with --column, "+
		"or the first visible sheet.")
	flags.StringArrayVar(&n.where, "where", nil, `Only the rows of the file where COLUMN=VALUE, e.g. "Scheduled Date=tomorrow", `+
		"or COLUMN!=VALUE to leave rows out. Repeatable: values for one column are alternatives, and every column "+
		"must match. A date is today, tomorrow, yesterday, 2026-09-25, or UK or US (25/09/2026, 09/25/2026); days are "+
		"FROM..TO (either end may be left open), last 7d or next 7d.")
}

// Names are the names given, from the rows --where keeps; at least one is needed. what
// says what they are, for the error without one.
func (n *NameFlags) Names(rt *Runtime, args []string, what string) ([]string, error) {
	if n.file != "" {
		if info, err := os.Stat(n.file); err != nil || info.IsDir() {
			return nil, Usagef("--from-file", "file %q does not exist", n.file)
		}
	}
	conditions, err := rowfilters.Parse(n.where, rt.Clock().Local())
	if err != nil {
		return nil, err
	}
	found, err := inputs.ReadNames(args, inputs.Options{Stdin: rt.Stdin, File: n.file, Column: n.column,
		Sheet: n.sheet, Where: conditions})
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, errs.Inputf("no %s given", what).WithHint("pass %s, '-' for stdin, or --from-file", what)
	}
	if len(conditions) > 0 {
		var kept []string
		for _, condition := range conditions {
			kept = append(kept, condition.Text)
		}
		rt.Console.Note("%d %s(s) from the rows where %s", len(found), strings.TrimSuffix(what, "s"), strings.Join(kept, " and "))
	}
	return found, nil
}

// TimeFlags are the options that name a window of time: --today, --yesterday, --since,
// or --from and --to.
type TimeFlags struct {
	today     bool
	yesterday bool
	since     string
	from      string
	to        string
}

// Add gives cmd the window options.
func (w *TimeFlags) Add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.BoolVar(&w.today, "today", false, "Since midnight, local time.")
	flags.BoolVar(&w.yesterday, "yesterday", false, "The whole of yesterday.")
	flags.StringVar(&w.since, "since", "", "The last span of time, e.g. 6h, 7d.")
	flags.StringVar(&w.from, "from", "", "From this day (YYYY-MM-DD, today or yesterday), whole, or this moment "+
		"(YYYY-MM-DDTHH:MM, local time; end it with Z for UTC).")
	flags.StringVar(&w.to, "to", "", "Up to and including this day (YYYY-MM-DD), or up to this moment.")
}

// Window is the window the options name, else fallback's.
func (w *TimeFlags) Window(rt *Runtime, fallback func(time.Time) timewindow.Window) (timewindow.Window, error) {
	var since time.Duration
	if w.since != "" {
		span, err := Duration("--since", w.since)
		if err != nil {
			return timewindow.Window{}, err
		}
		since = span
	}
	return timewindow.Choose(timewindow.Choice{Today: w.today, Yesterday: w.yesterday, Since: since, From: w.from, To: w.to,
		Default: fallback}, rt.Clock().Local())
}

// namedText is a text option whose help names what it takes (--schema FILE, not --schema
// string), as the Python's help does.
type namedText struct {
	text *string
	name string
}

func (n namedText) String() string { return *n.text }

func (n namedText) Set(text string) error {
	*n.text = text
	return nil
}

func (n namedText) Type() string { return n.name }

// schemaOption gives cmd --schema, and is where it is kept.
func schemaOption(cmd *cobra.Command) *string {
	schema := new(string)
	cmd.Flags().Var(namedText{schema, "FILE"}, "schema", "A JSON Schema file to check each document against as well, or wdl for "+
		"Logic Apps' own schema of a workflow definition, corrected (see "+brand.Suggest("logicapp schema")+"). A file named wdl is ./wdl.")
	return schema
}

// Paint is --colour and --no-colour on a command that writes a document: which of them
// was given last, or neither, which leaves it to the terminal.
type Paint struct{ asked *bool }

// Add gives cmd --colour and --no-colour.
func (p *Paint) Add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.Var(paintSwitch{p, true}, "colour", "Colour it, e.g. for less -R. Default: on a terminal, unless NO_COLOR is set.")
	flags.Var(paintSwitch{p, false}, "no-colour", "Never colour it.")
	for _, name := range []string{"colour", "no-colour"} {
		flags.Lookup(name).NoOptDefVal = "true"
	}
}

// Asked is colour (true), none (false), or nil when neither option was given.
func (p *Paint) Asked() *bool { return p.asked }

// Root turns colour on or off for everything the run writes when --colour or --no-colour
// was typed before the command's name: there it is the root's option, as it is to the
// Python ldo, and says how notes and warnings are written too, not the document alone.
// cobra reads an option wherever it is typed, and a command with a --colour of its own
// hides the root's, so the place is looked for here.
func (p *Paint) Root(rt *Runtime, cmd *cobra.Command) {
	if asked := rootPaint(cmd, rt.args); asked != nil {
		colour.Use(asked)
	}
}

// rootPaint is what the last --colour or --no-colour before the command's name said, or
// nil when there is none: args is the command line, and cmd the command it ran.
func rootPaint(cmd *cobra.Command, args []string) *bool {
	var asked *bool
	flags := cmd.Flags()
	for index := 0; index < len(args); index++ {
		word := args[index]
		if word == "-" || word == "--" || !strings.HasPrefix(word, "-") {
			// The command's name: what follows is its own.
			break
		}
		name, text, valued := strings.Cut(word, "=")
		if !strings.HasPrefix(name, "--") {
			// Short options: the last of them may take the next word as its value.
			if flag := flags.ShorthandLookup(name[len(name)-1:]); flag != nil && flag.NoOptDefVal == "" && !valued {
				index++
			}
			continue
		}
		name = name[2:]
		if name == "colour" || name == "no-colour" {
			given := true
			if parsed, err := strconv.ParseBool(text); valued && err == nil {
				given = parsed
			}
			choice := given == (name == "colour")
			asked = &choice
			continue
		}
		if flag := flags.Lookup(name); flag != nil && flag.NoOptDefVal == "" && !valued {
			index++
		}
	}
	return asked
}

// paintSwitch is one of the pair: giving it sets the choice to what it turns on.
type paintSwitch struct {
	paint *Paint
	on    bool
}

func (s paintSwitch) String() string { return "false" }

func (s paintSwitch) Set(text string) error {
	given, err := strconv.ParseBool(text)
	if err != nil {
		return err
	}
	// --colour=false is --no-colour, and the last of them given is the one meant.
	choice := given == s.on
	s.paint.asked = &choice
	return nil
}

func (s paintSwitch) Type() string { return "bool" }
