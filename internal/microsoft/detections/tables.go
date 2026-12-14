package detections

// Defender XDR's advanced hunting tables: their columns and types, for testing rules
// offline.
//
// The tool ships the 66 that Microsoft's advanced hunting reference lists
// (defender-tables.json, the Python ldo's own file, made there from the columns and types
// on each table's page). A repository can add tables of its own, or replace one, with a
// file of the same shape:
//
//	{"tables": {"MyTable": {"Timestamp": "datetime", "ReportId": "long", "Detail": "string"}}}
//
// So:
//
//	known := DefenderTables().With(mine)        // mine from ReadTables("tables.json")
//	Referenced(query, known.Names())            // the known tables a query names
//	RequiredColumns(query, known.Names())       // the columns Defender needs in its result

import (
	_ "embed" // for the shipped tables
	"sort"
	"strings"
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// TablesFile is the name of the file of Defender's tables the tool ships.
const TablesFile = "defender-tables.json"

//go:embed defender-tables.json
var shippedTables string

// ColumnTypes are the scalar types a Kusto column can have, in order.
var ColumnTypes = []string{"bool", "datetime", "decimal", "dynamic", "guid", "int", "long", "real", "string", "timespan"}

var columnTypes = setOf(ColumnTypes)

// Column is one of a table's columns: its name and its Kusto type.
type Column struct {
	Name string
	Type string
}

// Table is a table: its name and its columns, in the order they were written.
type Table struct {
	Name    string
	Columns []Column
}

// Type is the Kusto type of the table's column of that name, and whether it has one.
func (t Table) Type(column string) (string, bool) {
	for _, held := range t.Columns {
		if held.Name == column {
			return held.Type, true
		}
	}
	return "", false
}

// Has reports whether the table has a column of that name.
func (t Table) Has(column string) bool {
	_, has := t.Type(column)
	return has
}

// ColumnNames is the name of each of the table's columns, in order.
func (t Table) ColumnNames() []string {
	names := make([]string, len(t.Columns))
	for index, column := range t.Columns {
		names[index] = column.Name
	}
	return names
}

// Tables is tables by name, in the order they were written: the order is part of what is
// sent to the emulator, and decides which of two names as near is the one offered for a
// misspelt one.
type Tables []Table

// Get is the table of that name, and whether there is one.
func (t Tables) Get(name string) (Table, bool) {
	for _, table := range t {
		if table.Name == name {
			return table, true
		}
	}
	return Table{}, false
}

// Has reports whether there is a table of that name.
func (t Tables) Has(name string) bool {
	_, has := t.Get(name)
	return has
}

// Names is the name of each table, in order.
func (t Tables) Names() []string {
	names := make([]string, len(t))
	for index, table := range t {
		names[index] = table.Name
	}
	return names
}

// With is these tables and other's together, as a new list: a table of other's replaces
// the one of its name, where that one is, and any other comes after them all.
func (t Tables) With(other Tables) Tables {
	merged := append(Tables{}, t...)
	for _, table := range other {
		merged = merged.set(table)
	}
	return merged
}

// set is the tables with table in place of the one of its name, or after them all.
func (t Tables) set(table Table) Tables {
	for index := range t {
		if t[index].Name == table.Name {
			t[index] = table
			return t
		}
	}
	return append(t, table)
}

// copied is the tables with columns of their own, so that changing them changes no other.
func (t Tables) copied() Tables {
	tables := make(Tables, len(t))
	for index, table := range t {
		tables[index] = Table{Name: table.Name, Columns: append([]Column(nil), table.Columns...)}
	}
	return tables
}

// shipped is the tables the embedded file holds, read once.
var shipped = sync.OnceValue(func() Tables {
	document, err := loadJSON(shippedTables)
	if err != nil {
		panic(TablesFile + " is not JSON: " + err.Error())
	}
	tables, err := ParseTables(document, TablesFile)
	if err != nil {
		panic(err)
	}
	return tables
})

// DefenderTables is the Defender XDR tables the tool ships: each table's columns, in
// order, with their Kusto types. A new copy each time, so a caller may change it.
func DefenderTables() Tables {
	return shipped().copied()
}

// ReadTables is the tables a file of the shipped file's shape describes: an Input error
// saying what is wrong with it when it is not one.
func ReadTables(path string) (Tables, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return nil, err
	}
	document, err := loadJSON(file.Text)
	if err != nil {
		return nil, errs.Inputf("%s is not JSON: %v", path, err)
	}
	return ParseTables(document, path)
}

// ParseTables is {"tables": {name: {column: type}}} checked: names Kusto takes without
// quoting, and types Kusto has. source names where it came from, for the errors.
func ParseTables(document any, source string) (Tables, error) {
	object, _ := value.Normal(document).(yamltext.Ordered)
	held, _ := object.Get("tables")
	listed, isObject := held.(yamltext.Ordered)
	if !isObject {
		return nil, errs.Inputf("%s has no tables", source).
			WithHint("%s", `write {"tables": {"MyTable": {"Timestamp": "datetime", ...}}}`)
	}
	tables := Tables{}
	for _, pair := range listed {
		// The columns first, as the Python does: a table with a name Kusto would not take
		// and no columns is told of its columns.
		columns, err := parseColumns(pair.Key, pair.Value, source)
		if err != nil {
			return nil, err
		}
		if err := checkName(pair.Key, "table", source); err != nil {
			return nil, err
		}
		tables = tables.set(Table{Name: pair.Key, Columns: columns})
	}
	return tables, nil
}

func parseColumns(table string, held any, source string) ([]Column, error) {
	listed, _ := held.(yamltext.Ordered)
	if len(listed) == 0 {
		return nil, errs.Inputf("%s: table %s has no columns", source, table)
	}
	var columns []Column
	for _, pair := range listed {
		if err := checkName(pair.Key, "column", source); err != nil {
			return nil, err
		}
		kind, isText := pair.Value.(string)
		if !isText || !columnTypes[kind] {
			return nil, errs.Inputf("%s: %s.%s has the type %s, which Kusto does not have",
				source, table, pair.Key, pythonRepr(pair.Value)).
				WithHint("%s", "use one of "+strings.Join(sortedTypes(), ", "))
		}
		columns = append(columns, Column{Name: pair.Key, Type: kind})
	}
	return columns, nil
}

// sortedTypes is ColumnTypes in order, however a caller has left the list.
func sortedTypes() []string {
	types := append([]string(nil), ColumnTypes...)
	sort.Strings(types)
	return types
}

// checkName is an Input error for a name Kusto does not take without quoting: anything
// but letters, digits and _, starting with a letter or _.
func checkName(name, what, source string) error {
	text := []rune(name)
	if len(text) > 0 && isNameStart(text[0]) && runEnd(text, 1, isNameChar) == len(text) {
		return nil
	}
	return errs.Inputf("%s: %s is not a %s name Kusto takes without quoting", source, pythonRepr(name), what).
		WithHint("use letters, digits and _, starting with a letter or _")
}

// Referenced is the tables in known that query names, in the order it first names them.
// A table's name inside a string or a comment is not taken for the table: verbatim strings
// (@"...") double their quotes, the others escape with a backslash, and ``` strings span
// lines.
func Referenced(query string, known []string) []string {
	wanted := setOf(known)
	seen := map[string]bool{}
	var named []string
	text := []rune(query)
	for index := 0; index < len(text); {
		end, isName := tableToken(text, index)
		if name := string(text[index:end]); isName && wanted[name] && !seen[name] {
			seen[name] = true
			named = append(named, name)
		}
		index = end
	}
	return named
}

// tableToken is where what starts at index ends, and whether it is a name: a string or a
// comment whole, a name, or one character of anything else.
func tableToken(text []rune, index int) (end int, isName bool) {
	switch char := text[index]; {
	case char == '`':
		end = fencedEnd(text, index, "```")
	case char == '@':
		end = verbatimEnd(text, index+1, true)
	case char == '\'' || char == '"':
		end = escapedEnd(text, index)
	case char == '/':
		end = commentEnd(text, index)
	case isNameStart(char):
		return runEnd(text, index+1, isNameChar), true
	}
	return max(end, index+1), false
}

// RequiredColumns is the columns a custom detection's result must have for Defender to
// raise its alert, by Microsoft's rule for the tables the query reads: Timestamp always;
// with DeviceId and ReportId for a Defender for Endpoint table (Device...), nothing more
// for an Alert table, and ReportId for any other. These are how Defender finds the event a
// rule fired on.
func RequiredColumns(query string, known []string) []string {
	named := Referenced(query, known)
	alerts := len(named) > 0
	for _, name := range named {
		if strings.HasPrefix(name, "Device") {
			return []string{"Timestamp", "DeviceId", "ReportId"}
		}
		alerts = alerts && strings.HasPrefix(name, "Alert")
	}
	if alerts {
		return []string{"Timestamp"}
	}
	return []string{"Timestamp", "ReportId"}
}
