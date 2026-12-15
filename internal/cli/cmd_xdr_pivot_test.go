package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/xdr"
)

// The hunting APIs a pivot's query goes to: Graph's, and Defender for Endpoint's own.
const (
	graphHunting    = "POST /v1.0/security/runHuntingQuery"
	endpointHunting = "POST /api/advancedqueries/run"
)

// pivotColumns are the columns the pivot query answers with.
var pivotColumns = []string{"Indicator", "Table", "Column", "Events", "FirstSeen", "LastSeen", "Found"}

// pivotHas is the row a table answers with to say which columns it has.
func pivotHas(table string, columns ...string) map[string]any {
	return map[string]any{"Table": table, "Found": strings.Join(columns, ",")}
}

// pivotSeen is the row a table answers with for an indicator seen in one of its columns.
func pivotSeen(indicator, table, column string, events int, first, last string) map[string]any {
	return map[string]any{"Indicator": indicator, "Table": table, "Column": column, "Events": events, "FirstSeen": first, "LastSeen": last}
}

// pivotAnswer is runHuntingQuery's reply for the pivot query: its columns, and the rows
// given, each with null where it has nothing.
func pivotAnswer(rows ...map[string]any) map[string]any {
	schema, results := []any{}, []any{}
	for _, column := range pivotColumns {
		schema = append(schema, map[string]any{"name": column})
	}
	for _, row := range rows {
		result := map[string]any{}
		for _, column := range pivotColumns {
			result[column] = nil
		}
		result["Found"] = ""
		for key, value := range row {
			result[key] = value
		}
		results = append(results, result)
	}
	return map[string]any{"schema": schema, "results": results}
}

// The tenant's DeviceNetworkEvents, which lacks a column the reference lists, and an
// address seen in it.
var (
	pivotNetwork = pivotHas("DeviceNetworkEvents", "Timestamp", "RemoteIP", "LocalIP")
	pivotHit     = pivotSeen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 3, "2026-12-08T09:00:00Z", "2026-12-12T10:30:00Z")
)

// pivotGraph is Graph answering every hunting query with rows.
func pivotGraph(rows ...map[string]any) httpfake.Handler {
	return httpfake.Routes(httpfake.Route{Match: graphHunting, Reply: httpfake.JSON(pivotAnswer(rows...))})
}

// pivotTenant is a tenant with one table that says which columns it has, and an address
// seen in one of them, as the pivot query shapes them: the JSON shape's case.
func pivotTenant() httpfake.Handler {
	return pivotGraph(pivotHas("DeviceNetworkEvents", "Timestamp", "RemoteIP", "LocalIP", "InitiatingProcessRemoteSessionIP"),
		pivotSeen("203.0.113.7", "DeviceNetworkEvents", "RemoteIP", 3, testNow.Add(-48*time.Hour).Format(time.RFC3339),
			testNow.Add(-15*time.Minute).Format(time.RFC3339)))
}

// queriesAsked is the query of each hunting request the fake received, in order.
func queriesAsked(t *testing.T, h *harness) []string {
	t.Helper()
	var asked []string
	for _, seen := range h.transport.Seen() {
		var body map[string]any
		if err := json.Unmarshal([]byte(seen.Body), &body); err != nil {
			t.Fatalf("%s: %v", seen.Body, err)
		}
		if len(body) != 1 {
			t.Errorf("the body holds more than the query: %s", seen.Body)
		}
		asked = append(asked, body["Query"].(string))
	}
	return asked
}

// firstLine is the first line of what a command wrote to stderr.
func firstLine(stderr string) string {
	line, _, _ := strings.Cut(stderr, "\n")
	return line
}

func TestTheKindsTheCommandTakesAreTheOnesTheLibraryReads(t *testing.T) {
	h := newHarness(t, nil)
	samples := map[string]string{"ip": "203.0.113.7", "hash": strings.Repeat("ab", 32), "user": "alice@contoso.example"}
	for _, kind := range xdr.PivotKinds() {
		if !strings.HasPrefix(h.ok("xdr", "pivot", kind, samples[kind], "--show-query"), "let indicators = dynamic([") {
			t.Errorf("%s: %s", kind, h.out)
		}
	}
	if len(samples) != len(xdr.PivotKinds()) {
		t.Errorf("the library reads %v", xdr.PivotKinds())
	}
	// A kind is named as the library names it, in lower case.
	contains(t, usageError(h.fails(ExitUsage, "xdr", "pivot", "IP", "203.0.113.7", "--show-query")), `invalid value for KIND: "IP" is not one of ip, hash, user`)
}

func TestAPivotGoesThroughGraphAndSaysWhatItSearched(t *testing.T) {
	h := newHarness(t, pivotGraph(pivotNetwork, pivotHit))
	out := h.ok("xdr", "pivot", "ip", "203.0.113.7,192.0.2.9", "--table", "DeviceNetworkEvents", "-o", "json")
	asked := queriesAsked(t, h)
	if len(asked) != 1 || h.transport.Paths()[0] != graphHunting {
		t.Fatalf("%v", h.transport.Paths())
	}
	contains(t, asked[0], `dynamic(["203.0.113.7", "::ffff:203.0.113.7", "192.0.2.9", "::ffff:192.0.2.9"])`)
	var records []map[string]any
	if err := json.Unmarshal([]byte(out), &records); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{"indicator": "203.0.113.7", "kind": "ip", "table": "DeviceNetworkEvents", "column": "RemoteIP", "events": 3.0,
		"first_seen": "2026-12-08T09:00:00Z", "last_seen": "2026-12-12T10:30:00Z"}}
	if !reflect.DeepEqual(records, want) {
		t.Errorf("%v", records)
	}
	// The Python's own lines, the profile's name apart.
	if got, want := h.err.String(), "1 of 2 indicator(s) seen, the last 7d: searched 2 column(s) in 1 table(s) (profile dev)\n"+
		"not seen: 192.0.2.9\n"+
		"warning: not in this tenant's tables, so not searched: DeviceNetworkEvents.InitiatingProcessRemoteSessionIP\n"; got != want {
		t.Errorf("stderr:\n%s", got)
	}
}

func TestAPivotIsATableOfSightingsByDefault(t *testing.T) {
	h := newHarness(t, pivotGraph(pivotNetwork, pivotHit))
	args := []string{"xdr", "pivot", "ip", "203.0.113.7", "--table", "DeviceNetworkEvents"}
	if got, want := h.ok(append(args, "-o", "csv")...), "INDICATOR,TABLE,COLUMN,EVENTS,FIRST SEEN,LAST SEEN\n"+
		"203.0.113.7,DeviceNetworkEvents,RemoteIP,3,2026-12-08 09:00:00,2026-12-12 10:30:00\n"; got != want {
		t.Errorf("csv:\n%s", got)
	}
	if got, want := h.ok(args...), ""+
		"INDICATOR    TABLE                COLUMN    EVENTS  FIRST SEEN           LAST SEEN\n"+
		"-----------  -------------------  --------  ------  -------------------  -------------------\n"+
		"203.0.113.7  DeviceNetworkEvents  RemoteIP  3       2026-12-08 09:00:00  2026-12-12 10:30:00\n"; got != want {
		t.Errorf("table:\n%s", got)
	}
	if got, want := h.ok(append(args, "-o", "tsv")...), "203.0.113.7\tDeviceNetworkEvents\tRemoteIP\t3\t2026-12-08 09:00:00\t2026-12-12 10:30:00\n"; got != want {
		t.Errorf("tsv:\n%s", got)
	}
}

func TestIndicatorsComeFromStdinOrAFileAsNamesDo(t *testing.T) {
	h := newHarness(t, pivotGraph(pivotHas("DeviceFileEvents", "Timestamp", "SHA256", "SHA1", "MD5")))
	listed := filepath.Join(t.TempDir(), "iocs.csv")
	text := "hash,source\n" + strings.Repeat("AB", 32) + ",feed\n" + strings.Repeat("cd", 16) + ",feed\n"
	if err := os.WriteFile(listed, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"xdr", "pivot", "hash", "--table", "DeviceFileEvents"}
	h.ok(append(args, "-f", listed, "--column", "hash")...)
	fromFile := queriesAsked(t, h)[0]
	contains(t, fromFile, `dynamic(["`+strings.Repeat("ab", 32)+`", "`+strings.Repeat("cd", 16)+`"])`, `"SHA256"`, `"MD5"`)
	// Only the families given are searched: no SHA-1 was.
	if strings.Contains(fromFile, `"SHA1"`) {
		t.Errorf("SHA-1 is searched:\n%s", fromFile)
	}
	contains(t, h.err.String(), "0 of 2 indicator(s) seen")
	h.stdin = strings.Repeat("ef", 20) + "\n"
	h.ok(append(args, "-")...)
	contains(t, queriesAsked(t, h)[1], `"SHA1"`)
}

func TestAPivotThroughTheEndpointSearchesTheDeviceTablesAndSaysSo(t *testing.T) {
	// The endpoint API's own casing: Schema and Name, Results.
	reply := pivotAnswer(pivotNetwork, pivotHit)
	schema := []any{}
	for _, column := range pivotColumns {
		schema = append(schema, map[string]any{"Name": column})
	}
	h := newHarness(t, httpfake.Routes(httpfake.Route{Match: endpointHunting, Reply: httpfake.JSON(map[string]any{
		"Schema": schema, "Results": reply["results"]})}))
	h.ok("xdr", "pivot", "ip", "203.0.113.7", "--endpoint")
	asked := queriesAsked(t, h)[0]
	contains(t, asked, "DeviceNetworkEvents")
	if strings.Contains(asked, "EmailEvents") {
		t.Errorf("EmailEvents is searched:\n%s", asked)
	}
	notes := h.err.String()
	contains(t, notes, "left out, since the Defender for Endpoint API has the device tables only", "EmailEvents",
		// The device tables this reply said nothing of are not in the tenant.
		"not in this tenant, so not searched: DeviceEvents")
	if got, want := firstLine(notes), "1 of 1 indicator(s) seen, the last 7d: searched 2 column(s) in 1 table(s) (profile dev)"; got != want {
		t.Error(got)
	}
}

func TestAPivotThatCouldSearchNothingFailsAndNeverSaysNotSeen(t *testing.T) {
	h := newHarness(t, pivotGraph())
	stderr := h.fails(ExitError, "xdr", "pivot", "user", "alice@contoso.example", "--table", "IdentityLogonEvents")
	if h.out.String() != "" {
		t.Errorf("stdout: %s", h.out)
	}
	if got, want := stderr, "error: none of the tables to search are in this tenant: IdentityLogonEvents\n"+
		"hint: name a table it has with --table, or check the profile is for the right tenant\n"; got != want {
		t.Errorf("stderr:\n%s", got)
	}
	if strings.Contains(stderr, "not seen") {
		t.Error("it says not seen of what was not searched")
	}
}

func TestAPivotPastThirtyDaysSaysAdvancedHuntingKeepsNoMore(t *testing.T) {
	// A query takes a moment, so the window is checked a moment after it was worked out.
	var h *harness
	h = newHarness(t, httpfake.Routes(httpfake.Route{Match: graphHunting, Func: func(*http.Request) httpfake.Reply {
		h.clock.Advance(2 * time.Second)
		return httpfake.JSON(pivotAnswer(pivotNetwork))
	}}))
	args := []string{"xdr", "pivot", "ip", "203.0.113.7", "--table", "DeviceNetworkEvents"}
	h.ok(append(args, "--since", "45d")...)
	contains(t, h.err.String(), "0 of 1 indicator(s) seen, the last 45d", "warning: Advanced Hunting keeps 30 days of events, so nothing older is here")
	h.ok(append(args, "--since", "30d")...)
	if strings.Contains(h.err.String(), "Advanced Hunting keeps") {
		t.Errorf("the last 30 days are not past what is kept:\n%s", h.err)
	}
	// A window with no start reaches back past anything kept.
	h.ok(append(args, "--to", "2026-09-20")...)
	contains(t, h.err.String(), "up to 2026-09-20: searched", "warning: Advanced Hunting keeps 30 days of events")
}

func TestALongListOfIndicatorsNotSeenIsCutShort(t *testing.T) {
	h := newHarness(t, pivotGraph(pivotNetwork))
	var addresses []string
	for number := 1; number < 14; number++ {
		addresses = append(addresses, "192.0.2."+strconv.Itoa(number))
	}
	h.ok("xdr", "pivot", "ip", strings.Join(addresses, ","), "--table", "DeviceNetworkEvents")
	notes := h.err.String()
	contains(t, notes, "0 of 13 indicator(s) seen", "not seen: 192.0.2.1, 192.0.2.2, 192.0.2.3, 192.0.2.4, 192.0.2.5, 192.0.2.6, "+
		"192.0.2.7, 192.0.2.8, 192.0.2.9, 192.0.2.10 and 3 more\n")
	if strings.Contains(notes, "192.0.2.11") {
		t.Errorf("the list is not cut short:\n%s", notes)
	}
}

func TestTheQueryCanBeShownWithoutRunningIt(t *testing.T) {
	h := newHarness(t, nil) // any request would fail the test
	out := h.ok("xdr", "pivot", "user", "Alice@Contoso.Example", "--since", "30d", "--show-query")
	if !strings.HasPrefix(out, `let indicators = dynamic(["alice@contoso.example"]);`) {
		t.Error(out)
	}
	contains(t, out, "union isfuzzy=true", "IdentityLogonEvents", "| where At >= datetime(2026-08-25T12:00:00Z)\n")
	if len(h.transport.Seen()) != 0 || h.err.String() != "" {
		t.Errorf("%v %s", h.transport.Paths(), h.err)
	}
}

func TestWhatIsNotAnIndicatorIsRefusedBeforeAnythingRuns(t *testing.T) {
	h := newHarness(t, nil)
	if got := h.fails(ExitError, "xdr", "pivot", "ip", "10.0.0.0/8"); got != "error: not an IP address: 10.0.0.0/8\n"+
		"hint: give one address, such as 203.0.113.7 or 2001:db8::1 (a range is not searched)\n" {
		t.Error(got)
	}
	if got := h.fails(ExitError, "xdr", "pivot", "user", `a@b.example"]); DeviceInfo //`); !strings.HasPrefix(got, "error: not a user principal name: ") {
		t.Error(got)
	}
	contains(t, usageError(h.fails(ExitUsage, "xdr", "pivot", "url", "https://contoso.example")), `"url" is not one of ip, hash, user`)
	if got := h.fails(ExitError, "xdr", "pivot", "ip"); got != "error: no indicators given\nhint: pass indicators, '-' for stdin, or --from-file\n" {
		t.Error(got)
	}
	// With no kind there is nothing to read: a usage error, as a kind there is not is.
	h.fails(ExitUsage, "xdr", "pivot")
	if len(h.transport.Seen()) != 0 {
		t.Error(h.transport.Paths())
	}
}

// What follows has no test of its own in the Python, where Typer reads the options before
// the command runs: here the command reads them, in the Python's order.

func TestAPivotsOptionsAreReadBeforeAnythingRuns(t *testing.T) {
	h := newHarness(t, nil)
	args := []string{"xdr", "pivot", "ip", "203.0.113.7"}
	// -o and --sort are read even when only the query is asked for.
	contains(t, usageError(h.fails(ExitUsage, append(args, "--show-query", "-o", "xml")...)), `invalid value for --output: "xml" is not one of`)
	contains(t, usageError(h.fails(ExitUsage, append(args, "--show-query", "--sort", "events:sideways")...)), "invalid value for --sort")
	contains(t, usageError(h.fails(ExitUsage, append(args, "--since", "soon")...)), "invalid value for --since")
	contains(t, usageError(h.fails(ExitUsage, "xdr", "pivot", "ip", "-f", filepath.Join(t.TempDir(), "none.csv"))), "invalid value for --from-file")
	contains(t, h.fails(ExitError, append(args, "--today", "--since", "1h")...), "choose one time window")
	// No indicators is said before a window that cannot be read, as the Python says it.
	contains(t, h.fails(ExitError, "xdr", "pivot", "ip", "--since", "soon"), "error: no indicators given")
	if got := h.fails(ExitError, append(args, "--table", "DeviceNetworkEvent", "--table", "EmailEvents")...); got != "error: no table called DeviceNetworkEvent\n"+
		"hint: did you mean DeviceNetworkEvents?\n" {
		t.Error(got)
	}
	if got := h.fails(ExitError, append(args, "--endpoint", "--table", "EmailEvents,UrlClickEvents")...); got != "error: no table left to search for an IP address\n"+
		"hint: the Defender for Endpoint API has the device tables only: leave out --endpoint\n" {
		t.Error(got)
	}
	if len(h.transport.Seen()) != 0 {
		t.Error(h.transport.Paths())
	}
	// Tables are named with commas or by repeating the option, whatever their case, once each.
	out := h.ok(append(args, "--table", "emailevents,DeviceInfo", "--table", "EmailEvents", "--from", "2026-09-01", "--to", "2026-09-02", "--show-query")...)
	if strings.Count(out, "EmailEvents | getschema") != 1 || strings.Count(out, "DeviceInfo | getschema") != 1 || strings.Count(out, "getschema") != 2 ||
		!strings.Contains(out, "| where At >= datetime(2026-09-01T00:00:00Z) and At < datetime(2026-09-03T00:00:00Z)\n") {
		t.Error(out)
	}
}

func TestAPivotGivesUpWhereTheHuntingAPIRefusesIt(t *testing.T) {
	h := newHarness(t, httpfake.Routes(httpfake.Route{Match: graphHunting, Reply: httpfake.GraphError(403, "Forbidden", "no")}))
	stderr := h.fails(ExitError, "xdr", "pivot", "ip", "203.0.113.7")
	contains(t, stderr, "ThreatHunting.Read.All")
	if h.out.String() != "" || strings.Contains(stderr, "not seen") {
		t.Errorf("%s\n%s", h.out, stderr)
	}
	h.fails(ExitError, "xdr", "pivot", "ip", "203.0.113.7", "--endpoint")
	h.fails(ExitError, "xdr", "pivot", "ip", "203.0.113.7", "-p", "nobody")
}

func TestSightingsAreListedAsThePythonListsThem(t *testing.T) {
	// Each indicator's newest first, an address as it was given however the table spells
	// it, a count the service gives as text, and a sighting with no times.
	spelt := pivotSeen("::FFFF:203.0.113.7", "DeviceNetworkEvents", "LocalIP", 0, "2026-12-08T09:00:00.1234567Z", "2026-12-09T10:30:00.5Z")
	spelt["Events"] = "2"
	undated := pivotSeen("192.0.2.9", "EmailEvents", "SenderIPv4", 1, "", "")
	undated["FirstSeen"], undated["LastSeen"] = nil, nil
	h := newHarness(t, pivotGraph(
		pivotHas("DeviceNetworkEvents", "Timestamp", "RemoteIP", "LocalIP", "InitiatingProcessRemoteSessionIP"),
		pivotHas("EmailEvents", "Timestamp", "SenderIPv4", "SenderIPv6"),
		spelt, pivotHit, undated,
		pivotSeen("192.0.2.9", "DeviceNetworkEvents", "RemoteIP", 12, "2026-12-01T00:00:00Z", "2026-12-12T10:30:00Z"),
		// An indicator nobody asked for is not a sighting.
		pivotSeen("198.51.100.1", "EmailEvents", "SenderIPv4", 4, "2026-12-08T09:00:00Z", "2026-12-12T10:30:00Z")))
	args := []string{"xdr", "pivot", "ip", "203.0.113.7,192.0.2.9,2001:db8::1", "--table", "DeviceNetworkEvents,EmailEvents"}
	if got, want := h.ok(args...), ""+
		"INDICATOR    TABLE                COLUMN      EVENTS  FIRST SEEN           LAST SEEN\n"+
		"-----------  -------------------  ----------  ------  -------------------  -------------------\n"+
		"203.0.113.7  DeviceNetworkEvents  RemoteIP    3       2026-12-08 09:00:00  2026-12-12 10:30:00\n"+
		"203.0.113.7  DeviceNetworkEvents  LocalIP     2       2026-12-08 09:00:00  2026-12-09 10:30:00\n"+
		"192.0.2.9    DeviceNetworkEvents  RemoteIP    12      2026-12-01 00:00:00  2026-12-12 10:30:00\n"+
		"192.0.2.9    EmailEvents          SenderIPv4  1       -                    -\n"; got != want {
		t.Errorf("table:\n%s", got)
	}
	if got, want := h.err.String(), "2 of 3 indicator(s) seen, the last 7d: searched 5 column(s) in 2 table(s) (profile dev)\n"+
		"not seen: 2001:db8::1\n"; got != want {
		t.Errorf("stderr:\n%s", got)
	}
	if got, want := h.ok(append(args, "--sort", "events:desc", "--unique", "indicator", "-o", "csv")...), ""+
		"INDICATOR,TABLE,COLUMN,EVENTS,FIRST SEEN,LAST SEEN\n"+
		"192.0.2.9,DeviceNetworkEvents,RemoteIP,12,2026-12-01 00:00:00,2026-12-12 10:30:00\n"+
		"203.0.113.7,DeviceNetworkEvents,RemoteIP,3,2026-12-08 09:00:00,2026-12-12 10:30:00\n"; got != want {
		t.Errorf("sorted:\n%s", got)
	}
	// A column there is not cannot be sorted by: the sightings are not written.
	if got := h.fails(ExitError, append(args, "--sort", "nope")...); got != "error: there is no 'nope' column\n"+
		"hint: columns: INDICATOR, TABLE, COLUMN, EVENTS, FIRST SEEN, LAST SEEN\n" || h.out.String() != "" {
		t.Errorf("%s%s", h.out, got)
	}
	var records []map[string]any
	if err := json.Unmarshal([]byte(h.ok(append(args, "-o", "json")...)), &records); err != nil {
		t.Fatal(err)
	}
	// A time is to the second in JSON, as every time this tool writes is, and null when
	// there is none.
	if len(records) != 4 || records[1]["first_seen"] != "2026-12-08T09:00:00Z" || records[1]["last_seen"] != "2026-12-09T10:30:00Z" ||
		records[1]["events"] != 2.0 || records[1]["indicator"] != "203.0.113.7" || records[3]["first_seen"] != nil || records[3]["last_seen"] != nil {
		t.Errorf("%v", records)
	}
}

func TestAColumnOfSeveralValuesIsSearchedByWordAndCountedAsOne(t *testing.T) {
	// DeviceNetworkInfo holds a device's addresses as one text: the Python's query for it,
	// byte for byte, and its count of what was searched.
	args := []string{"xdr", "pivot", "ip", "203.0.113.7", "--table", "DeviceNetworkInfo"}
	h := newHarness(t, pivotGraph(pivotHas("DeviceNetworkInfo", "Timestamp", "IPAddresses", "IPv4Dhcp", "IPv6Dhcp"),
		pivotSeen("203.0.113.7", "DeviceNetworkInfo", "IPAddresses", 4, "2026-12-08T09:00:00Z", "2026-12-12T10:30:00Z")))
	if got, want := h.ok(append(args, "--from", "2026-12-01", "--to", "2026-12-02", "--show-query")...), ""+
		`let indicators = dynamic(["203.0.113.7", "::ffff:203.0.113.7"]);`+"\n"+
		`let terms = dynamic(["203.0.113.7"]);`+"\n"+
		"union isfuzzy=true\n"+
		"    (datatable(Indicator:string, Table:string, Column:string, Events:long, FirstSeen:datetime, LastSeen:datetime, Found:string)[]),\n"+
		`    (DeviceNetworkInfo | getschema | summarize Found = strcat_array(make_list(ColumnName), ",") | project Table = "DeviceNetworkInfo", Found),`+"\n"+
		"    (DeviceNetworkInfo\n"+
		`        | extend At = column_ifexists("Timestamp", datetime(null)), Text = tostring(column_ifexists("IPAddresses", ""))`+"\n"+
		"        | where At >= datetime(2026-12-01T00:00:00Z) and At < datetime(2026-12-03T00:00:00Z)\n"+
		"        | where Text has_any (terms)\n"+
		"        | mv-apply Indicator = terms to typeof(string) on (where Text has Indicator)\n"+
		`        | summarize Events = count(), FirstSeen = min(At), LastSeen = max(At) by Indicator, Table = "DeviceNetworkInfo", Column = "IPAddresses")`+"\n"; got != want {
		t.Errorf("query:\n%s", got)
	}
	if got, want := h.ok(args...), ""+
		"INDICATOR    TABLE              COLUMN       EVENTS  FIRST SEEN           LAST SEEN\n"+
		"-----------  -----------------  -----------  ------  -------------------  -------------------\n"+
		"203.0.113.7  DeviceNetworkInfo  IPAddresses  4       2026-12-08 09:00:00  2026-12-12 10:30:00\n"; got != want {
		t.Errorf("table:\n%s", got)
	}
	if got, want := h.err.String(), "1 of 1 indicator(s) seen, the last 7d: searched 1 column(s) in 1 table(s) (profile dev)\n"; got != want {
		t.Errorf("stderr:\n%s", got)
	}
}
