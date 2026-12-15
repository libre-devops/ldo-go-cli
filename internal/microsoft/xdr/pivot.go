package xdr

// Where an indicator has been seen: one Advanced Hunting query over every table holding
// its kind.
//
// Handed an address, a file's hash or a user, the first question is where it has been
// seen. Answering it by hand means knowing which of Defender XDR's tables has a column for
// it, and what each table calls that column (RemoteIP, IPAddress, SenderIPv4). This writes
// the query from the tables' own columns instead:
//
//   - PlanPivot reads the indicators, picks the columns by their names, and writes the
//     query;
//   - the caller runs it, through Graph's runHuntingQuery or Defender for Endpoint's API;
//   - ReadPivot makes sightings of the reply, and says which tables and columns were
//     searched.
//
// Tenants differ: a table comes with a product a tenant may not have, and Microsoft adds
// and renames columns. One name the service does not know fails a whole query, so this one
// is written to survive that. Each table is its own part of a union isfuzzy=true, which
// drops a part whose table is missing; each column is read through column_ifexists, which
// reads as empty when it is missing; and each table also answers with the columns it
// really has (getschema), so "not seen" can be told from "not searched".
//
// The query is fixed text around values checked first: an address as Python's ipaddress
// reads one, a hash by its length and digits, a user principal name by a pattern, and the
// window as datetimes written here. Table and column names come from the schema, and are
// checked as names.

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/sorting"
	"github.com/libre-devops/ldo-go-cli/internal/core/timewindow"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// MaxIndicators is the most indicators one query looks for: a longer list is run in parts.
const MaxIndicators = 1000

// DevicePrefix starts the name of each table Defender for Endpoint's own hunting API has:
// the device ones.
const DevicePrefix = "Device"

// PivotColumn is one of a table's columns: its name and its Kusto type.
type PivotColumn struct {
	Name string
	Type string
}

// PivotTable is a table that may be searched: its name and its columns, in the table's
// own order. Tables, and a table's columns, are taken to have a name each.
type PivotTable struct {
	Name    string
	Columns []PivotColumn
}

// family is one sort of value: the names of the columns holding one, and of those holding
// several as text (a device's addresses, say), each matched whole. lists is nil for a
// family with no such columns.
type family struct {
	name    string
	columns *regexp.Regexp
	lists   *regexp.Regexp
}

// word is what Python's \w matches, which the Python ldo's patterns are written with: a
// letter or a digit of any script, or an underscore. Go's own \w is ASCII alone, and would
// pass over a column the Python picks and then refuses for its name.
const word = `[\p{L}\p{N}_]`

// families are the sorts of value, in order.
var families = []family{
	{name: "ip", columns: regexp.MustCompile(`^` + word + `*(?:IP|IPv4|IPv6|I[Pp]Address)$`),
		lists: regexp.MustCompile(`^` + word + `*IPAddresses$`)},
	{name: "sha256", columns: regexp.MustCompile(`^` + word + `*SHA256$`)},
	{name: "sha1", columns: regexp.MustCompile(`^` + word + `*SHA1$`)},
	{name: "md5", columns: regexp.MustCompile(`^` + word + `*MD5$`)},
	{name: "user", columns: regexp.MustCompile(`^` + word + `*(?:Upn|UPN)$`)},
}

// pivotKind is what a person asks for: the families it can be (a hash is told apart by
// its length), what an error message calls it, and what reads one indicator of it.
type pivotKind struct {
	name     string
	families []string
	called   string
	read     func(text string) (PivotIndicator, error)
}

// pivotKinds are the kinds of indicator, in order.
var pivotKinds = []pivotKind{
	{name: "ip", families: []string{"ip"}, called: "an IP address", read: readIP},
	{name: "hash", families: []string{"sha256", "sha1", "md5"}, called: "a hash", read: readHash},
	{name: "user", families: []string{"user"}, called: "a user", read: readUser},
}

var (
	pivotName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	ipText    = regexp.MustCompile(`^[0-9A-Fa-f:.]{2,45}$`)
	hexText   = regexp.MustCompile(`^[0-9A-Fa-f]+$`)
	// A user principal name, in the characters Entra ID allows before the @ (and + and #,
	// which guests' names have). Letters with accents are left out: the query compares in
	// lower case, and Kusto and this do not lower every letter alike.
	upnText = regexp.MustCompile(`^[A-Za-z0-9'._!#^~+-]{1,64}@[A-Za-z0-9.-]{1,255}$`)
)

// hashLengths is the family of hash each length is.
var hashLengths = map[int]string{32: "md5", 40: "sha1", 64: "sha256"}

const (
	// pivotAnswer is the columns every part of the query answers with, so a tenant with
	// none of the tables still answers, with no rows.
	pivotAnswer = "datatable(Indicator:string, Table:string, Column:string, Events:long, " +
		"FirstSeen:datetime, LastSeen:datetime, Found:string)[]"
	pivotSummary = "summarize Events = count(), FirstSeen = min(At), LastSeen = max(At)"
)

// PivotIndicator is one value to look for: as it was given, the family of column that
// holds it, and the spellings searched, in lower case (an IPv4 address also as IPv6
// writes it).
type PivotIndicator struct {
	Given    string
	Family   string
	Searched []string
}

// PivotSearch is one table to search: its column of time ("" when it has none), the
// columns holding one value each, and the columns holding several as text.
type PivotSearch struct {
	Table   string
	Time    string
	Columns []string
	Lists   []string
}

// PivotPlan is what to look for and where: the indicators, each table's columns, and the
// window. LeftOut names tables with a column for it that this plan may not search (those
// Defender for Endpoint's API lacks).
type PivotPlan struct {
	Kind       string
	Indicators []PivotIndicator
	Searches   []PivotSearch
	Window     timewindow.Window
	LeftOut    []string
}

// Query is the KQL that finds the indicators, and says what each table has.
func (p PivotPlan) Query() string {
	return PivotQuery(p.Indicators, p.Searches, p.Window)
}

// Sighting is one place an indicator was seen: the table and column, how many events, and
// when the first and the last of them were (the zero time when the reply gives none).
// Kind is the indicator's family (a hash's is sha256, sha1 or md5).
type Sighting struct {
	Indicator string
	Kind      string
	Table     string
	Column    string
	Events    int
	FirstSeen time.Time
	LastSeen  time.Time
}

// PivotFound is what a pivot found, and what it really searched. Searched has each table
// the tenant answered for, with the columns it has; MissingTables the tables it does not
// have; MissingColumns the columns its tables lack, as Table.Column; NotSeen the
// indicators found nowhere.
type PivotFound struct {
	Sightings      []Sighting
	Searched       []PivotSearch
	MissingTables  []string
	MissingColumns []string
	NotSeen        []string
}

// PivotKinds are the kinds of indicator, in order: ip, hash and user.
func PivotKinds() []string {
	names := make([]string, len(pivotKinds))
	for index, kind := range pivotKinds {
		names[index] = kind.name
	}
	return names
}

// ReadIndicators is the indicators values name, each checked as kind (ip, hash or user),
// without repeats. An Input error for one that is not, for none, and for more than one
// query takes.
func ReadIndicators(kind string, values []string) ([]PivotIndicator, error) {
	asked, known := kindNamed(kind)
	if !known {
		return nil, errs.Inputf("unknown kind of indicator: %s", kind).WithHint("use %s", strings.Join(PivotKinds(), ", "))
	}
	var found []PivotIndicator
	seen := map[string]bool{}
	for _, value := range values {
		text := util.PythonStrip(value)
		if text == "" {
			continue
		}
		indicator, err := asked.read(text)
		if err != nil {
			return nil, err
		}
		if !seen[indicator.Searched[0]] {
			seen[indicator.Searched[0]] = true
			found = append(found, indicator)
		}
	}
	if len(found) == 0 {
		return nil, errs.Inputf("no indicators given")
	}
	if len(found) > MaxIndicators {
		return nil, errs.Inputf("%s indicators is more than one query looks for (%s)", util.Grouped(float64(len(found)), 0),
			util.Grouped(MaxIndicators, 0)).WithHint("split the list, and run it in parts")
	}
	return found, nil
}

// PivotSearches is each of tables with a column for one of the families named, in the
// tables' order, with those columns. A column holding one value must be text; one holding
// several is read as text whatever its type. An error for a family there is not, and for a
// table or column whose name is not one: a caller's mistake, since a schema's names are
// checked as it is read.
func PivotSearches(names []string, tables []PivotTable) ([]PivotSearch, error) {
	chosen, err := familiesNamed(names)
	if err != nil {
		return nil, err
	}
	var found []PivotSearch
	for _, table := range tables {
		var single, several []string
		for _, column := range table.Columns {
			if column.Type == "string" && holdsOne(chosen, column.Name) {
				single = append(single, column.Name)
			}
		}
		for _, column := range table.Columns {
			if holdsSeveral(chosen, column.Name) {
				several = append(several, column.Name)
			}
		}
		if len(single) == 0 && len(several) == 0 {
			continue
		}
		if err := requireNames(slices.Concat([]string{table.Name}, single, several)); err != nil {
			return nil, err
		}
		found = append(found, PivotSearch{Table: table.Name, Time: PivotTimeColumn(table.Columns), Columns: single, Lists: several})
	}
	return found, nil
}

// PlanPivot is the search for values of kind in window, over the tables with a column for
// it: just the tables only names when it names any, and just the device tables with
// deviceTablesOnly (for Defender for Endpoint's API, which has no others).
func PlanPivot(kind string, values []string, tables []PivotTable, window timewindow.Window, only []string,
	deviceTablesOnly bool) (PivotPlan, error) {
	indicators, err := ReadIndicators(kind, values)
	if err != nil {
		return PivotPlan{}, err
	}
	var given []string
	for _, indicator := range indicators {
		if !slices.Contains(given, indicator.Family) {
			given = append(given, indicator.Family)
		}
	}
	everywhere, err := PivotSearches(given, tables)
	if err != nil {
		return PivotPlan{}, err
	}
	asked, _ := kindNamed(kind)
	wanted, err := onlyNamed(everywhere, only, asked, tables)
	if err != nil {
		return PivotPlan{}, err
	}
	var leftOut []string
	if deviceTablesOnly {
		var devices []PivotSearch
		for _, search := range wanted {
			if strings.HasPrefix(search.Table, DevicePrefix) {
				devices = append(devices, search)
			} else {
				leftOut = append(leftOut, search.Table)
			}
		}
		wanted = devices
	}
	if len(wanted) == 0 {
		return PivotPlan{}, errs.Inputf("no table left to search for %s", asked.called).
			WithHint("the Defender for Endpoint API has the device tables only: leave out --endpoint")
	}
	return PivotPlan{Kind: kind, Indicators: indicators, Searches: wanted, Window: window, LeftOut: leftOut}, nil
}

// PivotQuery is the KQL looking for indicators in each of wanted inside window. Each table
// answers twice: once with the columns it has (Found), once with a row for each indicator
// and column it was seen in.
func PivotQuery(indicators []PivotIndicator, wanted []PivotSearch, window timewindow.Window) string {
	var spellings []string
	for _, indicator := range indicators {
		spellings = append(spellings, indicator.Searched...)
	}
	lines := []string{"let indicators = dynamic(" + kqlList(spellings) + ");"}
	if slices.ContainsFunc(wanted, func(search PivotSearch) bool { return len(search.Lists) > 0 }) {
		// Text holding several values is searched by word, which finds an address however
		// it is written, so each indicator's first spelling is enough there.
		terms := make([]string, len(indicators))
		for index, indicator := range indicators {
			terms[index] = indicator.Searched[0]
		}
		lines = append(lines, "let terms = dynamic("+kqlList(terms)+");")
	}
	parts := []string{"    (" + pivotAnswer + ")"}
	for _, search := range wanted {
		parts = append(parts, "    "+schemaPart(search.Table))
		if len(search.Columns) > 0 {
			parts = append(parts, "    "+columnsPart(search, window))
		}
		for _, column := range search.Lists {
			parts = append(parts, "    "+listPart(search, column, window))
		}
	}
	lines = append(lines, "union isfuzzy=true", strings.Join(parts, ",\n"))
	return strings.Join(lines, "\n")
}

// ReadPivot is result (of planned's Query) as what was found and what was searched.
func ReadPivot(planned PivotPlan, result render.QueryResult) PivotFound {
	has := map[string][]string{}
	for _, row := range result.Rows {
		if columns := fields.Text(row, "Found"); columns != "" {
			has[fields.Text(row, "Table")] = strings.Split(columns, ",")
		}
	}
	found := searched(planned.Searches, has)
	found.Sightings = sightings(planned.Indicators, result)
	for _, indicator := range planned.Indicators {
		seen := slices.ContainsFunc(found.Sightings, func(sighting Sighting) bool { return sighting.Indicator == indicator.Given })
		if !seen {
			found.NotSeen = append(found.NotSeen, indicator.Given)
		}
	}
	return found
}

// PivotTimeColumn is the column a table's events are dated by: Timestamp, else its first
// datetime, else "".
func PivotTimeColumn(columns []PivotColumn) string {
	for _, column := range columns {
		if column.Name == "Timestamp" {
			return "Timestamp"
		}
	}
	for _, column := range columns {
		if column.Type == "datetime" {
			return column.Name
		}
	}
	return ""
}

// kindNamed is the kind of that name, and whether there is one.
func kindNamed(name string) (pivotKind, bool) {
	for _, kind := range pivotKinds {
		if kind.name == name {
			return kind, true
		}
	}
	return pivotKind{}, false
}

// familiesNamed is the family of each name: an error for a name that is none.
func familiesNamed(names []string) ([]family, error) {
	chosen := make([]family, 0, len(names))
	for _, name := range names {
		index := slices.IndexFunc(families, func(known family) bool { return known.name == name })
		if index < 0 {
			return nil, fmt.Errorf("no family of columns called %s", util.PythonRepr(name))
		}
		chosen = append(chosen, families[index])
	}
	return chosen, nil
}

func holdsOne(chosen []family, column string) bool {
	return slices.ContainsFunc(chosen, func(known family) bool { return known.columns.MatchString(column) })
}

func holdsSeveral(chosen []family, column string) bool {
	return slices.ContainsFunc(chosen, func(known family) bool { return known.lists != nil && known.lists.MatchString(column) })
}

// readIP is an address: IPv4 as itself and as IPv6 writes it (::ffff:203.0.113.7, which
// device events hold), IPv6 in its short form. An address is one as Python's ipaddress
// reads one, which netip agrees with once the pattern has left out a zone: four numbers
// with no leading zero, or IPv6, which may end as an IPv4 address.
func readIP(text string) (PivotIndicator, error) {
	if !ipText.MatchString(text) {
		return PivotIndicator{}, notAnAddress(text)
	}
	address, err := netip.ParseAddr(text)
	if err != nil {
		return PivotIndicator{}, notAnAddress(text)
	}
	if address.Is6() && !address.Is4In6() {
		// netip writes the short form in lower case, as Python's ipaddress does.
		return PivotIndicator{Given: text, Family: "ip", Searched: []string{address.String()}}, nil
	}
	plain := address.Unmap().String()
	return PivotIndicator{Given: text, Family: "ip", Searched: []string{plain, "::ffff:" + plain}}, nil
}

func notAnAddress(text string) error {
	return errs.Inputf("not an IP address: %s", text).
		WithHint("give one address, such as 203.0.113.7 or 2001:db8::1 (a range is not searched)")
}

// readHash is a file's hash: MD5, SHA-1 or SHA-256, by how long it is.
func readHash(text string) (PivotIndicator, error) {
	// Hexadecimal digits are a byte each, so the length in bytes is the one in characters.
	name, known := hashLengths[len(text)]
	if !hexText.MatchString(text) || !known {
		return PivotIndicator{}, errs.Inputf("not an MD5, SHA-1 or SHA-256 hash: %s", text).
			WithHint("a hash is 32, 40 or 64 hexadecimal characters")
	}
	return PivotIndicator{Given: text, Family: name, Searched: []string{strings.ToLower(text)}}, nil
}

// readUser is a user, by user principal name.
func readUser(text string) (PivotIndicator, error) {
	if !upnText.MatchString(text) {
		return PivotIndicator{}, errs.Inputf("not a user principal name: %s", text).
			WithHint("give the sign-in name, such as alice@contoso.example: letters without " +
				"accents, digits and ' . _ - ! # ^ ~ + before the @")
	}
	return PivotIndicator{Given: text, Family: "user", Searched: []string{strings.ToLower(text)}}, nil
}

// requireNames checks table and column names, which go into the query as they are, so
// each must be a name.
func requireNames(names []string) error {
	for _, name := range names {
		if !pivotName.MatchString(name) {
			return errors.New("not a table or column name: " + util.PythonRepr(name))
		}
	}
	return nil
}

// onlyNamed is the searches for the tables named (whatever the case of A to Z), or all of
// them when none are. An Input error for a name that is no table, or a table with no
// column of this kind.
func onlyNamed(everywhere []PivotSearch, named []string, asked pivotKind, tables []PivotTable) ([]PivotSearch, error) {
	if len(named) == 0 {
		return everywhere, nil
	}
	// Names are compared as the PowerShell twin compares them: folding case changes more
	// than A to Z, so a Kelvin sign would name a table that has a K.
	byName := map[string]PivotSearch{}
	for _, search := range everywhere {
		byName[util.ASCIILower(search.Table)] = search
	}
	var wanted []PivotSearch
	for _, name := range named {
		search, found := byName[util.ASCIILower(name)]
		if !found {
			return nil, noSuchTable(name, asked, tables, everywhere)
		}
		if !slices.ContainsFunc(wanted, func(chosen PivotSearch) bool { return chosen.Table == search.Table }) {
			wanted = append(wanted, search)
		}
	}
	return wanted, nil
}

// noSuchTable is the error for a name that is no table to search: a table with no column
// for the kind, or no table at all, with the nearest name when one is near.
func noSuchTable(name string, asked pivotKind, tables []PivotTable, everywhere []PivotSearch) error {
	searchable := make([]string, len(everywhere))
	for index, search := range everywhere {
		searchable[index] = search.Table
	}
	// Each table by its name in lower case, in the tables' order: of two that differ only
	// in case, the later is the one a name finds, at the place of the earlier.
	var lowered, known []string
	for _, table := range tables {
		folded := util.ASCIILower(table.Name)
		if index := slices.Index(lowered, folded); index >= 0 {
			known[index] = table.Name
			continue
		}
		lowered, known = append(lowered, folded), append(known, table.Name)
	}
	if index := slices.Index(lowered, util.ASCIILower(name)); index >= 0 {
		return errs.Inputf("%s has no column for %s", known[index], asked.called).
			WithHint("the tables that do: %s", strings.Join(searchable, ", "))
	}
	guess, near := util.Closest(name, searchable)
	if !near || guess == "" {
		guess, near = util.Closest(name, known)
	}
	if near && guess != "" {
		return errs.Inputf("no table called %s", name).WithHint("did you mean %s?", guess)
	}
	return errs.Inputf("no table called %s", name).WithHint("use one of %s", strings.Join(searchable, ", "))
}

// kqlList is values as a list in KQL, as Python's json.dumps writes one ([] for none).
func kqlList(values []string) string {
	return jsontext.Dumps(values, 0)
}

// schemaPart is the columns table really has, as one row: how ReadPivot knows it was
// searched.
func schemaPart(table string) string {
	return "(" + table + ` | getschema | summarize Found = strcat_array(make_list(ColumnName), ",")` +
		` | project Table = "` + table + `", Found)`
}

// readColumn is KQL for a column's value, empty where the table has no such column.
func readColumn(column string) string {
	return `column_ifexists("` + column + `", "")`
}

// dated is the lines giving each row its time as At, and keeping the window's rows. more
// is anything else the first of them is to add.
func dated(search PivotSearch, window timewindow.Window, more string) []string {
	if search.Time == "" {
		return []string{"| extend At = datetime(null)" + more}
	}
	lines := []string{`| extend At = column_ifexists("` + search.Time + `", datetime(null))` + more}
	var bounds []string
	if !window.Start.IsZero() {
		bounds = append(bounds, "At >= "+kqlTime(window.Start))
	}
	if !window.End.IsZero() {
		bounds = append(bounds, "At < "+kqlTime(window.End))
	}
	if len(bounds) > 0 {
		lines = append(lines, "| where "+strings.Join(bounds, " and "))
	}
	return lines
}

// columnsPart is one table's rows with an indicator in a column that holds one value: a
// row for each indicator and column. The table is read once, however many columns it has.
func columnsPart(search PivotSearch, window timewindow.Window) string {
	lines := append([]string{search.Table}, dated(search, window, "")...)
	matches := make([]string, len(search.Columns))
	for index, column := range search.Columns {
		matches[index] = readColumn(column) + " in~ (indicators)"
	}
	lines = append(lines, "| where "+strings.Join(matches, "\n            or "))
	if len(search.Columns) == 1 {
		column := search.Columns[0]
		lines = append(lines, "| "+pivotSummary+" by Indicator = tolower("+readColumn(column)+"), "+
			`Table = "`+search.Table+`", Column = "`+column+`"`)
		return queryPartOf(lines)
	}
	pairs := make([]string, len(search.Columns))
	for index, column := range search.Columns {
		pairs[index] = `pack_array("` + column + `", ` + readColumn(column) + ")"
	}
	lines = append(lines,
		"| mv-expand Hit = pack_array(\n            "+strings.Join(pairs, ",\n            ")+")",
		"| extend Column = tostring(Hit[0]), Indicator = tolower(tostring(Hit[1]))",
		"| where Indicator in (indicators)",
		"| "+pivotSummary+` by Indicator, Table = "`+search.Table+`", Column`)
	return queryPartOf(lines)
}

// listPart is one table's rows with an indicator among the several values column holds as
// text: found by word, so 10.0.0.5 is not found in 10.0.0.50.
func listPart(search PivotSearch, column string, window timewindow.Window) string {
	lines := append([]string{search.Table}, dated(search, window, ", Text = tostring("+readColumn(column)+")")...)
	lines = append(lines,
		"| where Text has_any (terms)",
		"| mv-apply Indicator = terms to typeof(string) on (where Text has Indicator)",
		"| "+pivotSummary+` by Indicator, Table = "`+search.Table+`", Column = "`+column+`"`)
	return queryPartOf(lines)
}

// queryPartOf is lines as one part of the union.
func queryPartOf(lines []string) string {
	return "(" + strings.Join(lines, "\n        ") + ")"
}

// searched is what the tenant let the plan search: each table it answered for with the
// columns it has, the tables it does not have, and the columns its tables lack.
func searched(planned []PivotSearch, has map[string][]string) PivotFound {
	var found PivotFound
	for _, search := range planned {
		there, answered := has[search.Table]
		if !answered {
			found.MissingTables = append(found.MissingTables, search.Table)
			continue
		}
		if search.Time != "" && !slices.Contains(there, search.Time) {
			// Without its time no row is inside the window, so nothing here was searched.
			found.MissingColumns = append(found.MissingColumns, search.Table+"."+search.Time)
			continue
		}
		columns, lists := among(search.Columns, there), among(search.Lists, there)
		found.MissingColumns = append(found.MissingColumns, lacking(search, there)...)
		if len(columns) > 0 || len(lists) > 0 {
			found.Searched = append(found.Searched, PivotSearch{Table: search.Table, Time: search.Time, Columns: columns, Lists: lists})
		}
	}
	return found
}

// among is the columns that are there, in their own order.
func among(columns, there []string) []string {
	var kept []string
	for _, column := range columns {
		if slices.Contains(there, column) {
			kept = append(kept, column)
		}
	}
	return kept
}

// lacking is the columns of search its table lacks, as Table.Column. A column the table
// has under another spelling (IpAddress for IPAddress) is not lacking: the schema holds
// both, since Defender and a Sentinel workspace spell some differently.
func lacking(search PivotSearch, there []string) []string {
	spelt := make([]string, len(there))
	for index, column := range there {
		spelt[index] = util.ASCIILower(column)
	}
	var missing []string
	for _, column := range slices.Concat(search.Columns, search.Lists) {
		if !slices.Contains(there, column) && !slices.Contains(spelt, util.ASCIILower(column)) {
			missing = append(missing, search.Table+"."+column)
		}
	}
	return missing
}

// sightings is the rows that are sightings, one for each indicator, table and column: the
// spellings of one indicator are added together. In the order the indicators were given,
// each indicator's newest first.
func sightings(indicators []PivotIndicator, result render.QueryResult) []Sighting {
	bySpelling := map[string]PivotIndicator{}
	order := map[string]int{}
	for position, indicator := range indicators {
		order[indicator.Given] = position
		for _, spelling := range indicator.Searched {
			bySpelling[spelling] = indicator
		}
	}
	var merged []Sighting
	for _, row := range result.Rows {
		indicator, known := bySpelling[strings.ToLower(fields.Text(row, "Indicator"))]
		if !known {
			// Not a sighting: a table's answer about its columns names no indicator.
			continue
		}
		seen := sightingFrom(indicator, row)
		index := slices.IndexFunc(merged, func(held Sighting) bool {
			return held.Indicator == seen.Indicator && held.Table == seen.Table && held.Column == seen.Column
		})
		if index < 0 {
			merged = append(merged, seen)
			continue
		}
		merged[index] = together(merged[index], seen)
	}
	// By the least significant key first: each sort keeps ties in the order it found.
	sortByText(merged, func(sighting Sighting) string { return sighting.Column })
	sortByText(merged, func(sighting Sighting) string { return sighting.Table })
	slices.SortStableFunc(merged, newestFirstSeen)
	slices.SortStableFunc(merged, func(first, second Sighting) int {
		return cmp.Compare(order[first.Indicator], order[second.Indicator])
	})
	return merged
}

func sightingFrom(indicator PivotIndicator, row fields.Object) Sighting {
	return Sighting{
		Indicator: indicator.Given, Kind: indicator.Family, Table: fields.Text(row, "Table"), Column: fields.Text(row, "Column"),
		Events: fields.Int(row["Events"]), FirstSeen: seenAt(row, "FirstSeen"), LastSeen: seenAt(row, "LastSeen"),
	}
}

// seenAt is a time of the reply's to the microsecond, as the Python ldo holds one: Kusto
// writes a seventh digit, and two sightings that differ only in it are in order of table.
func seenAt(row fields.Object, key string) time.Time {
	return fields.When(row, key).Truncate(time.Microsecond)
}

// together is two spellings of one indicator in one column, as one sighting.
func together(first, second Sighting) Sighting {
	merged := first
	merged.Events = first.Events + second.Events
	if !second.FirstSeen.IsZero() && (first.FirstSeen.IsZero() || second.FirstSeen.Before(first.FirstSeen)) {
		merged.FirstSeen = second.FirstSeen
	}
	if second.LastSeen.After(first.LastSeen) {
		merged.LastSeen = second.LastSeen
	}
	return merged
}

// sortByText sorts found by a text of each, in the natural order, keeping ties as they
// were and the blanks last.
func sortByText(found []Sighting, text func(Sighting) string) {
	slices.SortStableFunc(found, func(first, second Sighting) int {
		a, b := text(first), text(second)
		switch blankA, blankB := sorting.Blank(a), sorting.Blank(b); {
		case blankA && blankB:
			return 0
		case blankA:
			return 1
		case blankB:
			return -1
		}
		return sorting.Compare(a, b)
	})
}

// newestFirstSeen orders two sightings by when each was last seen, the later first, and
// one with no time after any with one.
func newestFirstSeen(first, second Sighting) int {
	switch {
	case first.LastSeen.IsZero() && second.LastSeen.IsZero():
		return 0
	case first.LastSeen.IsZero():
		return 1
	case second.LastSeen.IsZero():
		return -1
	}
	return second.LastSeen.Compare(first.LastSeen)
}
