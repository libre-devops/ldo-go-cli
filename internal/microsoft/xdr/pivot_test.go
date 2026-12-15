package xdr

// PlanPivot, PivotQuery and ReadPivot against the cases they share with the Python ldo and
// LibreDevOpsHelpers.
//
// fakes/sharedcases' pivot.json holds what each case is given and what the Python package
// makes of it, with the tables and the columns each family is looked for in. It is
// recorded in the Python repository, and copied here: when the tables change
// (defender-tables.json), copy both.

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/timewindow"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

var week = timewindow.Window{Start: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC), Label: "x"}

// given is what a case is given. The rest of it is what the package makes of that: the
// indicators read, the query written, what a reply was read as, or the error and its hint.
var given = []string{"name", "kind", "values", "tables", "from", "to", "rows"}

// answerColumns are the columns the pivot query answers with.
var answerColumns = []string{"Indicator", "Table", "Column", "Events", "FirstSeen", "LastSeen", "Found"}

// shippedTables is the tables the tool ships, as a pivot takes them.
func shippedTables() []PivotTable {
	var tables []PivotTable
	for _, table := range detections.DefenderTables() {
		columns := make([]PivotColumn, len(table.Columns))
		for index, column := range table.Columns {
			columns[index] = PivotColumn{Name: column.Name, Type: column.Type}
		}
		tables = append(tables, PivotTable{Name: table.Name, Columns: columns})
	}
	return tables
}

// tableOf is a table of columns, each a name and then its type.
func tableOf(name string, columns ...string) PivotTable {
	table := PivotTable{Name: name}
	for index := 0; index < len(columns); index += 2 {
		table.Columns = append(table.Columns, PivotColumn{Name: columns[index], Type: columns[index+1]})
	}
	return table
}

// has is the row a table answers with to say which columns it has.
func has(table string, columns ...string) map[string]any {
	return map[string]any{"Table": table, "Found": strings.Join(columns, ",")}
}

// seen is the row a table answers with for an indicator seen in one of its columns; first
// and last are text, or nil for none.
func seen(indicator, table, column string, events int, first, last any) map[string]any {
	return map[string]any{"Indicator": indicator, "Table": table, "Column": column, "Events": float64(events),
		"FirstSeen": first, "LastSeen": last, "Found": ""}
}

// reply is rows as the service answers with them: every column, null where a row has none.
func reply(rows ...map[string]any) render.QueryResult {
	filled := make([]map[string]any, len(rows))
	for index, row := range rows {
		filled[index] = map[string]any{}
		for _, column := range answerColumns {
			filled[index][column] = row[column]
		}
	}
	return render.QueryResult{Columns: answerColumns, Rows: filled}
}

// moment is the time a case gives, and the zero time when it gives none.
func moment(t *testing.T, shared yamltext.Ordered, key string) time.Time {
	t.Helper()
	text := sharedcases.Text(shared, key)
	if text == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// stamp is a time as the cases write one, or nil for none.
func stamp(moment time.Time) any {
	if moment.IsZero() {
		return nil
	}
	return moment.Format("2006-01-02T15:04:05Z")
}

// texts is the text items of the list a case holds under key.
func texts(shared yamltext.Ordered, key string) []string {
	held, _ := shared.Get(key)
	items, _ := held.([]any)
	found := []string{}
	for _, item := range items {
		found = append(found, item.(string))
	}
	return found
}

// rowsOf is the rows a case says the service answered with, as a reply holds them.
func rowsOf(shared yamltext.Ordered) []map[string]any {
	held, _ := shared.Get("rows")
	items, _ := held.([]any)
	rows := []map[string]any{}
	for _, item := range items {
		row := map[string]any{}
		for _, pair := range item.(yamltext.Ordered) {
			row[pair.Key] = pair.Value
		}
		rows = append(rows, row)
	}
	return rows
}

// listed is texts as a list a case holds.
func listed(values []string) []any {
	items := make([]any, len(values))
	for index, value := range values {
		items[index] = value
	}
	return items
}

// refusal is an error as a case writes one: its message, and its hint or null.
func refusal(t *testing.T, err error) yamltext.Ordered {
	t.Helper()
	if !errs.Is(err, errs.Input) {
		t.Fatalf("not an Input error: %v", err)
	}
	var hint any
	if text := errs.HintOf(err); text != "" {
		hint = text
	}
	return yamltext.Ordered{{Key: "error", Value: err.Error()}, {Key: "hint", Value: hint}}
}

// madeOf is what the package makes of what a case is given.
func madeOf(t *testing.T, shared yamltext.Ordered) yamltext.Ordered {
	t.Helper()
	kind, values := sharedcases.Text(shared, "kind"), texts(shared, "values")
	if !shared.Has("tables") {
		read, err := ReadIndicators(kind, values)
		if err != nil {
			return refusal(t, err)
		}
		indicators := []any{}
		for _, indicator := range read {
			indicators = append(indicators, yamltext.Ordered{{Key: "given", Value: indicator.Given},
				{Key: "family", Value: indicator.Family}, {Key: "searched", Value: listed(indicator.Searched)}})
		}
		return yamltext.Ordered{{Key: "indicators", Value: indicators}}
	}
	window := timewindow.Window{Start: moment(t, shared, "from"), End: moment(t, shared, "to"), Label: "x"}
	planned, err := PlanPivot(kind, values, shippedTables(), window, texts(shared, "tables"), false)
	if err != nil {
		return refusal(t, err)
	}
	if !shared.Has("rows") {
		return yamltext.Ordered{{Key: "query", Value: planned.Query()}}
	}
	found := ReadPivot(planned, render.QueryResult{Columns: answerColumns, Rows: rowsOf(shared)})
	sightings := []any{}
	for _, sighting := range found.Sightings {
		sightings = append(sightings, yamltext.Ordered{{Key: "indicator", Value: sighting.Indicator}, {Key: "kind", Value: sighting.Kind},
			{Key: "table", Value: sighting.Table}, {Key: "column", Value: sighting.Column}, {Key: "events", Value: sighting.Events},
			{Key: "first_seen", Value: stamp(sighting.FirstSeen)}, {Key: "last_seen", Value: stamp(sighting.LastSeen)}})
	}
	searches := []any{}
	for _, search := range found.Searched {
		var dated any
		if search.Time != "" {
			dated = search.Time
		}
		searches = append(searches, yamltext.Ordered{{Key: "table", Value: search.Table}, {Key: "time", Value: dated},
			{Key: "columns", Value: listed(search.Columns)}, {Key: "lists", Value: listed(search.Lists)}})
	}
	return yamltext.Ordered{{Key: "found", Value: yamltext.Ordered{{Key: "sightings", Value: sightings}, {Key: "searched", Value: searches},
		{Key: "missing_tables", Value: listed(found.MissingTables)}, {Key: "missing_columns", Value: listed(found.MissingColumns)},
		{Key: "not_seen", Value: listed(found.NotSeen)}}}}
}

// expected is what a case says the package makes of what it is given: all but that.
func expected(shared yamltext.Ordered) yamltext.Ordered {
	rest := yamltext.Ordered{}
	for _, pair := range shared {
		if !slices.Contains(given, pair.Key) {
			rest = append(rest, pair)
		}
	}
	return rest
}

// listedTables is every table the tool ships, in its order: the column its events are
// dated by, and each column an indicator is looked for in with its family, in the table's
// order.
func listedTables(t *testing.T) []any {
	t.Helper()
	tables := shippedTables()
	single, several := map[string]string{}, map[string]string{}
	for _, known := range families {
		searches, err := PivotSearches([]string{known.name}, tables)
		if err != nil {
			t.Fatal(err)
		}
		for _, search := range searches {
			for _, column := range search.Columns {
				single[search.Table+"."+column] = known.name
			}
			for _, column := range search.Lists {
				several[search.Table+"."+column] = known.name
			}
		}
	}
	found := []any{}
	for _, table := range tables {
		columns, lists := yamltext.Ordered{}, yamltext.Ordered{}
		for _, column := range table.Columns {
			if name, held := single[table.Name+"."+column.Name]; held {
				columns = append(columns, yamltext.Pair{Key: column.Name, Value: name})
			}
			if name, held := several[table.Name+"."+column.Name]; held {
				lists = append(lists, yamltext.Pair{Key: column.Name, Value: name})
			}
		}
		var dated any
		if name := PivotTimeColumn(table.Columns); name != "" {
			dated = name
		}
		found = append(found, yamltext.Ordered{{Key: "table", Value: table.Name}, {Key: "time", Value: dated},
			{Key: "columns", Value: columns}, {Key: "lists", Value: lists}})
	}
	return found
}

func TestACaseGivesWhatTheSharedCasesSay(t *testing.T) {
	for _, shared := range sharedcases.Cases(t, "pivot") {
		t.Run(sharedcases.Name(shared), func(t *testing.T) {
			if got, want := sharedcases.Shape(madeOf(t, shared)), sharedcases.Shape(expected(shared)); got != want {
				t.Errorf("\n got %s\nwant %s", got, want)
			}
		})
	}
}

func TestTheSharedFileHoldsTheTablesTheKindsAndTheLimitOfThePackage(t *testing.T) {
	// The columns are chosen by name from the schema the tool ships, so a change to the
	// schema, or to the names a family goes by, shows here as the columns it adds or drops.
	// Key order is part of it: a table's columns are searched in the table's own order.
	shared := sharedcases.File(t, "pivot")
	about, _ := shared.Get("about")
	version, _ := shared.Get("version")
	kinds := yamltext.Ordered{}
	for _, kind := range pivotKinds {
		kinds = append(kinds, yamltext.Pair{Key: kind.name, Value: listed(kind.families)})
	}
	cases := []any{}
	for _, item := range sharedcases.Cases(t, "pivot") {
		remade := yamltext.Ordered{}
		for _, key := range given {
			if held, has := item.Get(key); has {
				remade = append(remade, yamltext.Pair{Key: key, Value: held})
			}
		}
		cases = append(cases, append(remade, madeOf(t, item)...))
	}
	document := yamltext.Ordered{{Key: "about", Value: about}, {Key: "version", Value: version}, {Key: "kinds", Value: kinds},
		{Key: "limits", Value: yamltext.Ordered{{Key: "indicators", Value: MaxIndicators}}}, {Key: "tables", Value: listedTables(t)},
		{Key: "cases", Value: cases}}
	for _, pair := range document {
		wanted, _ := shared.Get(pair.Key)
		if got, want := sharedcases.Shape(pair.Value), sharedcases.Shape(wanted); got != want {
			t.Errorf("%s:\n got %s\nwant %s", pair.Key, got, want)
		}
	}
	if got, want := document.Keys(), shared.Keys(); !slices.Equal(got, want) {
		t.Errorf("the file holds %v, and this makes %v", want, got)
	}
}

func TestEachSortOfCaseIsAmongTheSharedCases(t *testing.T) {
	made := map[string]bool{}
	for _, shared := range sharedcases.Cases(t, "pivot") {
		made[strings.Join(madeOf(t, shared).Keys(), ",")] = true
	}
	for _, sort := range []string{"indicators", "query", "found", "error,hint"} {
		if !made[sort] {
			t.Errorf("no case makes %s", sort)
		}
	}
}

func TestEveryKindIsMadeOfFamiliesAndHasAReaderAndAName(t *testing.T) {
	for _, kind := range pivotKinds {
		for _, name := range kind.families {
			if !slices.ContainsFunc(families, func(known family) bool { return known.name == name }) {
				t.Errorf("%s: no family called %s", kind.name, name)
			}
		}
		if kind.read == nil || kind.called == "" {
			t.Errorf("%s has no reader, or no name", kind.name)
		}
	}
	if got := PivotKinds(); !slices.Equal(got, []string{"ip", "hash", "user"}) {
		t.Error(got)
	}
}

func TestMoreIndicatorsThanOneQueryTakesAreRefused(t *testing.T) {
	var addresses []string
	for number := range 1001 {
		addresses = append(addresses, fmt.Sprintf("10.0.%d.%d", number/256, number%256))
	}
	_, err := ReadIndicators("ip", addresses)
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "1,001 indicators is more than one query looks for") {
		t.Errorf("%v", err)
	}
	if read, err := ReadIndicators("ip", addresses[:1000]); err != nil || len(read) != 1000 {
		t.Errorf("%d %v", len(read), err)
	}
}

func TestTheEndpointAPISearchesTheDeviceTablesAndNamesTheRest(t *testing.T) {
	planned, err := PlanPivot("ip", []string{"203.0.113.7"}, shippedTables(), week, nil, true)
	if err != nil || len(planned.Searches) == 0 {
		t.Fatalf("%+v %v", planned, err)
	}
	for _, search := range planned.Searches {
		if !strings.HasPrefix(search.Table, "Device") {
			t.Errorf("%s is searched", search.Table)
		}
	}
	if !slices.Contains(planned.LeftOut, "EmailEvents") || strings.Contains(planned.Query(), "EmailEvents") {
		t.Errorf("left out %v", planned.LeftOut)
	}
	_, err = PlanPivot("ip", []string{"203.0.113.7"}, shippedTables(), week, []string{"EmailEvents"}, true)
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "no table left to search for an IP address") ||
		!strings.Contains(errs.HintOf(err), "leave out --endpoint") {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
}

func TestATableThatIsNearlyOneIsGuessedAt(t *testing.T) {
	_, err := PlanPivot("ip", []string{"203.0.113.7"}, shippedTables(), week, []string{"DeviceNetworkEvent"}, false)
	if !errs.Is(err, errs.Input) || errs.HintOf(err) != "did you mean DeviceNetworkEvents?" {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
	_, err = PlanPivot("hash", []string{strings.Repeat("ab", 32)}, shippedTables(), week, []string{"Nothing"}, false)
	if !errs.Is(err, errs.Input) || !strings.HasPrefix(errs.HintOf(err), "use one of AlertEvidence, ") {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
}

func TestATableWithNoTimeIsSearchedWholeAndAWindowMayHaveNoEnds(t *testing.T) {
	undated := []PivotTable{tableOf("Assets", "Name", "string", "PublicIP", "string")}
	planned, err := PlanPivot("ip", []string{"203.0.113.7"}, undated, week, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []PivotSearch{{Table: "Assets", Columns: []string{"PublicIP"}}}; !reflect.DeepEqual(planned.Searches, want) {
		t.Errorf("%+v", planned.Searches)
	}
	if query := planned.Query(); !strings.Contains(query, "| extend At = datetime(null)\n") || strings.Contains(query, "| where At") {
		t.Error(query)
	}
	openEnded, err := PlanPivot("ip", []string{"203.0.113.7"}, shippedTables(), timewindow.Window{Label: "ever"}, nil, false)
	if err != nil || strings.Contains(openEnded.Query(), "| where At") {
		t.Errorf("%s %v", openEnded.Query(), err)
	}
}

func TestOnlyTextColumnsHoldOneValueAndANameThatIsNotOneIsRefused(t *testing.T) {
	odd := []PivotTable{tableOf("Events", "Timestamp", "datetime", "RemoteIP", "long", "LocalIP", "string")}
	searches, err := PivotSearches([]string{"ip"}, odd)
	if want := []PivotSearch{{Table: "Events", Time: "Timestamp", Columns: []string{"LocalIP"}}}; err != nil || !reflect.DeepEqual(searches, want) {
		t.Errorf("%+v %v", searches, err)
	}
	// A caller's mistake, which the Python raises as a ValueError: not an error of ours.
	_, err = PivotSearches([]string{"ip"}, []PivotTable{tableOf("T | take 1", "RemoteIP", "string")})
	if err == nil || errs.As(err) != nil || err.Error() != "not a table or column name: 'T | take 1'" {
		t.Errorf("%v", err)
	}
}

func TestAColumnOfSeveralValuesIsSearchedByTheFirstSpellingAlone(t *testing.T) {
	planned, err := PlanPivot("ip", []string{"::ffff:10.0.0.5", "2001:db8::1"}, shippedTables(), week, []string{"DeviceNetworkInfo"}, false)
	if err != nil || !strings.Contains(planned.Query(), `let terms = dynamic(["10.0.0.5", "2001:db8::1"]);`) {
		t.Fatalf("%s %v", planned.Query(), err)
	}
	found := ReadPivot(planned, reply(has("DeviceNetworkInfo", "Timestamp", "IPAddresses"),
		seen("10.0.0.5", "DeviceNetworkInfo", "IPAddresses", 1, nil, nil)))
	if want := []PivotSearch{{Table: "DeviceNetworkInfo", Time: "Timestamp", Lists: []string{"IPAddresses"}}}; !reflect.DeepEqual(found.Searched, want) {
		t.Errorf("%+v", found.Searched)
	}
	if len(found.Sightings) != 1 || found.Sightings[0].Indicator != "::ffff:10.0.0.5" || found.Sightings[0].Column != "IPAddresses" {
		t.Errorf("%+v", found.Sightings)
	}
}

// What follows has no test of its own in the Python: each is something Go's own functions
// do differently from Python's, held here to the Python's answer.

func TestAnIndicatorIsTrimmedAsThePythonTrimsIt(t *testing.T) {
	// Python's strip takes off the information separators (U+001C to U+001F) and a no-break
	// space, which strings.TrimSpace does not all take off.
	read, err := ReadIndicators("ip", []string{"\x1c203.0.113.7\x1f", "\u00a0 10.0.0.5\u2028", "\x1e", "\t"})
	if err != nil || len(read) != 2 || read[0].Given != "203.0.113.7" || read[1].Given != "10.0.0.5" {
		t.Errorf("%+v %v", read, err)
	}
	// A zero-width space is no white space to either, so it is part of what is refused.
	if _, err := ReadIndicators("ip", []string{"203.0.113.7\u200b"}); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
}

func TestAnAddressIsOneAsThePythonReadsOne(t *testing.T) {
	// What Go's net/netip and Python's ipaddress are known to read apart, or to write apart.
	for given, searched := range map[string][]string{
		"0.0.0.0":                 {"0.0.0.0", "::ffff:0.0.0.0"},
		"::ffff:0:0":              {"0.0.0.0", "::ffff:0.0.0.0"},
		"::FFFF:192.0.2.1":        {"192.0.2.1", "::ffff:192.0.2.1"},
		"0:0:0:0:0:FFFF:C000:201": {"192.0.2.1", "::ffff:192.0.2.1"},
		"64:ff9b::192.0.2.1":      {"64:ff9b::c000:201"},
		"::fffe:192.0.2.1":        {"::fffe:c000:201"},
		"ABCD:EF01::":             {"abcd:ef01::"},
		"0001:0002:0003:0004:0005:0006:0007:0008": {"1:2:3:4:5:6:7:8"},
	} {
		read, err := ReadIndicators("ip", []string{given})
		if err != nil || len(read) != 1 || !slices.Equal(read[0].Searched, searched) {
			t.Errorf("%s: %+v %v", given, read, err)
		}
	}
	for _, refused := range []string{"1", "1.2.3.04", "1.2.3.4.", ".1.2.3.4", "::ffff:1.2.3.04", "::00001", "1::2:3:4:5:6:7:8",
		"1:2:3:4:5:6::1.2.3.4", "::1.2.3.4.5", "1.2.3.4::", "::g", "fe80::1%1", "1:2:3:4:5:6:7:8:", "::1.2.3", "a.b.c.d",
		strings.Repeat("0000:", 9) + "0"} {
		if _, err := ReadIndicators("ip", []string{refused}); !errs.Is(err, errs.Input) || err.Error() != "not an IP address: "+refused {
			t.Errorf("%s: %v", refused, err)
		}
	}
}

func TestAFamilyThereIsNotIsTheCallersMistake(t *testing.T) {
	if _, err := PivotSearches([]string{"url"}, shippedTables()); err == nil || errs.As(err) != nil {
		t.Errorf("%v", err)
	}
	// A column in another script is one of a family to the Python's pattern, and so is
	// refused for its name, not passed over.
	_, err := PivotSearches([]string{"ip"}, []PivotTable{tableOf("Events", "\u00c9cranIP", "string")})
	if err == nil || err.Error() != "not a table or column name: '\u00c9cranIP'" {
		t.Errorf("%v", err)
	}
}

func TestOfTwoTablesThatDifferOnlyInCaseTheLaterIsTheOneANameFinds(t *testing.T) {
	tables := []PivotTable{tableOf("Assets", "PublicIP", "string"), tableOf("Notes", "Text", "string"), tableOf("NOTES", "Text", "string")}
	_, err := PlanPivot("ip", []string{"203.0.113.7"}, tables, week, []string{"notes"}, false)
	if !errs.Is(err, errs.Input) || err.Error() != "NOTES has no column for an IP address" || errs.HintOf(err) != "the tables that do: Assets" {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
	// A name near no table to search, and near one with no column for the kind, is that one.
	_, err = PlanPivot("ip", []string{"203.0.113.7"}, tables, week, []string{"Note"}, false)
	if err == nil || err.Error() != "no table called Note" || errs.HintOf(err) != "did you mean NOTES?" {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
	// With no table to search at all, there is nothing left, whatever the API.
	_, err = PlanPivot("user", []string{"alice@contoso.example"}, tables, week, nil, false)
	if !errs.Is(err, errs.Input) || err.Error() != "no table left to search for a user" {
		t.Errorf("%v", err)
	}
}

func TestSightingsThatDifferByLessThanAMicrosecondAreInOrderOfTable(t *testing.T) {
	// Kusto writes seven digits, and the Python ldo's times hold six: the seventh is not
	// what puts one sighting before another.
	planned, err := PlanPivot("ip", []string{"203.0.113.7"}, shippedTables(), week, []string{"EmailEvents", "DeviceNetworkEvents"}, false)
	if err != nil {
		t.Fatal(err)
	}
	found := ReadPivot(planned, reply(has("EmailEvents", "Timestamp", "SenderIPv4"), has("DeviceNetworkEvents", "Timestamp", "RemoteIP"),
		seen("203.0.113.7", "EmailEvents", "SenderIPv4", 1, "2026-12-10T09:00:00.1234569Z", "2026-12-10T09:00:00.1234569Z"),
		seen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 1, "2026-12-10T09:00:00.1234561Z", "2026-12-10T09:00:00.1234561Z"),
		seen("::FFFF:203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 2, nil, "2026-12-10T09:00:00.1234560Z")))
	if len(found.Sightings) != 2 || found.Sightings[0].Table != "DeviceNetworkEvents" || found.Sightings[0].Events != 3 ||
		found.Sightings[1].Table != "EmailEvents" || len(found.NotSeen) != 0 {
		t.Errorf("%+v", found)
	}
}

// placed is each sighting as a line: where it was seen, how often, and when.
func placed(found PivotFound) []string {
	lines := make([]string, len(found.Sightings))
	for index, sighting := range found.Sightings {
		first, last := "-", "-"
		if !sighting.FirstSeen.IsZero() {
			first = sighting.FirstSeen.UTC().Format(time.RFC3339)
		}
		if !sighting.LastSeen.IsZero() {
			last = sighting.LastSeen.UTC().Format(time.RFC3339)
		}
		lines[index] = strings.Join([]string{sighting.Indicator, sighting.Table, sighting.Column, strconv.Itoa(sighting.Events), first, last}, " ")
	}
	return lines
}

// twoTables is a plan for two addresses over two tables, and the rows saying each table is
// there with its columns.
func twoTables(t *testing.T) (PivotPlan, []map[string]any) {
	t.Helper()
	planned, err := PlanPivot("ip", []string{"203.0.113.7", "192.0.2.9"}, shippedTables(), week, []string{"EmailEvents", "DeviceNetworkEvents"}, false)
	if err != nil {
		t.Fatal(err)
	}
	return planned, []map[string]any{
		has("DeviceNetworkEvents", "Timestamp", "RemoteIP", "LocalIP", "InitiatingProcessRemoteSessionIP"),
		has("EmailEvents", "Timestamp", "SenderIPv4", "SenderIPv6")}
}

func TestTwoSpellingsOfOneAddressInOneColumnAreOneSightingFromTheFirstToTheLast(t *testing.T) {
	// What the Python makes of each: the events of both, from the earlier first sight to
	// the later last, whichever spelling the reply gives first and whether or not each has
	// its times.
	planned, there := twoTables(t)
	mapped := "::ffff:203.0.113.7"
	for name, rows := range map[string][]map[string]any{
		"the second spelling seen earlier and later": {
			seen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 1, "2026-12-10T09:00:00Z", "2026-12-10T10:00:00Z"),
			seen(mapped, "DeviceNetworkEvents", "RemoteIP", 2, "2026-12-08T09:00:00Z", "2026-12-11T10:00:00Z")},
		"the first spelling with no times": {
			seen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 1, nil, nil),
			seen(mapped, "DeviceNetworkEvents", "RemoteIP", 2, "2026-12-08T09:00:00Z", "2026-12-11T10:00:00Z")},
		"the second spelling with no times": {
			seen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 1, "2026-12-08T09:00:00Z", "2026-12-11T10:00:00Z"),
			seen(mapped, "DeviceNetworkEvents", "RemoteIP", 2, nil, nil)},
	} {
		found := ReadPivot(planned, reply(append(slices.Clone(there), rows...)...))
		want := []string{"203.0.113.7 DeviceNetworkEvents RemoteIP 3 2026-12-08T09:00:00Z 2026-12-11T10:00:00Z"}
		if got := placed(found); !slices.Equal(got, want) || !slices.Equal(found.NotSeen, []string{"192.0.2.9"}) {
			t.Errorf("%s: %v, not seen %v", name, got, found.NotSeen)
		}
	}
}

func TestSightingsWithNoTimeFollowTheDatedOnesInOrderOfTableAndColumn(t *testing.T) {
	// The Python's order: the indicators as they were given, each one's newest first, then
	// those with no time by table and column, a blank name after any other.
	planned, there := twoTables(t)
	found := ReadPivot(planned, reply(append(slices.Clone(there),
		seen("203.0.113.7", "EmailEvents", "SenderIPv4", 1, nil, nil),
		seen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 2, nil, nil),
		seen("203.0.113.7", "DeviceNetworkEvents", "LocalIP", 3, nil, nil),
		seen("192.0.2.9", "EmailEvents", "SenderIPv4", 5, "2026-12-08T09:00:00Z", "2026-12-11T10:00:00Z"),
		seen("192.0.2.9", "DeviceNetworkEvents", "LocalIP", 6, nil, nil))...))
	if got, want := placed(found), []string{
		"203.0.113.7 DeviceNetworkEvents LocalIP 3 - -",
		"203.0.113.7 DeviceNetworkEvents RemoteIP 2 - -",
		"203.0.113.7 EmailEvents SenderIPv4 1 - -",
		"192.0.2.9 EmailEvents SenderIPv4 5 2026-12-08T09:00:00Z 2026-12-11T10:00:00Z",
		"192.0.2.9 DeviceNetworkEvents LocalIP 6 - -"}; !slices.Equal(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
	unnamed := seen("203.0.113.7", "DeviceNetworkEvents", "", 5, nil, nil)
	unnamed["Column"] = nil
	found = ReadPivot(planned, reply(append(slices.Clone(there),
		seen("203.0.113.7", "", "RemoteIP", 1, nil, nil),
		seen("203.0.113.7", "EmailEvents", "", 2, nil, nil),
		seen("203.0.113.7", "EmailEvents", "SenderIPv4", 3, nil, nil),
		seen("203.0.113.7", "", "", 4, nil, nil),
		unnamed,
		seen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 6, nil, nil))...))
	if got, want := placed(found), []string{
		"203.0.113.7 DeviceNetworkEvents RemoteIP 6 - -",
		"203.0.113.7 DeviceNetworkEvents  5 - -",
		"203.0.113.7 EmailEvents SenderIPv4 3 - -",
		"203.0.113.7 EmailEvents  2 - -",
		"203.0.113.7  RemoteIP 1 - -",
		"203.0.113.7   4 - -"}; !slices.Equal(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
}

func TestAQueryForNoIndicatorsLooksForAnEmptyList(t *testing.T) {
	// A library caller's own query: the Python writes json.dumps([]), never null.
	planned, err := PlanPivot("ip", []string{"203.0.113.7"}, shippedTables(), week, []string{"EmailEvents", "DeviceNetworkInfo"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := PivotQuery(nil, planned.Searches[:1], week); !strings.HasPrefix(got, "let indicators = dynamic([]);\nunion isfuzzy=true\n") {
		t.Error(got)
	}
	if got := PivotQuery(nil, planned.Searches, week); !strings.HasPrefix(got, "let indicators = dynamic([]);\nlet terms = dynamic([]);\nunion isfuzzy=true\n") {
		t.Error(got)
	}
}

func TestATableWhoseNameIsNotOneIsNeverPlannedFor(t *testing.T) {
	// The Python's ValueError: the tables are the caller's, and a name goes into the query.
	_, err := PlanPivot("ip", []string{"203.0.113.7"}, []PivotTable{tableOf("Bad Name", "Timestamp", "datetime", "RemoteIP", "string")}, week, nil, false)
	if err == nil || errs.As(err) != nil || err.Error() != "not a table or column name: 'Bad Name'" {
		t.Errorf("%v", err)
	}
	// A column whose name is not one is no column for an address, so it is not searched.
	_, err = PlanPivot("ip", []string{"203.0.113.7"}, []PivotTable{tableOf("Notes", "Timestamp", "datetime", "Remote IP", "string")}, week, nil, false)
	if err == nil || err.Error() != "no table left to search for an IP address" {
		t.Errorf("%v", err)
	}
}
