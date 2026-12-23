package detections

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

func TestTheShippedTablesAreTheOnesMicrosoftsReferenceLists(t *testing.T) {
	known := DefenderTables()
	if len(known) != 66 {
		t.Fatalf("%d tables, want 66", len(known))
	}
	process, _ := known.Get("DeviceProcessEvents")
	// Defender holds AdditionalFields' JSON as text, where a workspace's copy has it parsed.
	for column, want := range map[string]string{"Timestamp": "datetime", "ReportId": "long", "AdditionalFields": "string"} {
		if got, _ := process.Type(column); got != want {
			t.Errorf("DeviceProcessEvents.%s is %q, want %q", column, got, want)
		}
	}
	for _, added := range []string{"TenantId", "TimeGenerated", "Type", "SourceSystem", "MachineGroup"} {
		if process.Has(added) {
			t.Errorf("DeviceProcessEvents has %s, which a workspace adds", added)
		}
	}
	// Two columns, not two spellings: the reference gives each its own meaning.
	if !process.Has("LogonId") || !process.Has("LogonID") {
		t.Errorf("DeviceProcessEvents' logon columns: %v", process.ColumnNames())
	}
	// A column Microsoft spells two ways is there in both.
	for _, name := range []string{"CloudAppEvents", "IdentityLogonEvents"} {
		table, _ := known.Get(name)
		if !table.Has("Isp") || !table.Has("ISP") {
			t.Errorf("%s has not both Isp and ISP", name)
		}
	}
	identity, _ := known.Get("IdentityInfo")
	if !identity.Has("AccountUpn") || identity.Has("AccountUPN") {
		t.Errorf("IdentityInfo's columns: %v", identity.ColumnNames())
	}
	for _, table := range known {
		for _, column := range table.Columns {
			if !columnTypes[column.Type] {
				t.Errorf("%s.%s has the type %s", table.Name, column.Name, column.Type)
			}
		}
	}
}

// The file is the Python ldo's own, byte for byte: its tables in its order.
func TestTheShippedTablesAreInTheFilesOrder(t *testing.T) {
	var file struct {
		Tables map[string]map[string]string
	}
	if err := json.Unmarshal([]byte(shippedTables), &file); err != nil {
		t.Fatal(err)
	}
	known := DefenderTables()
	if len(file.Tables) != len(known) {
		t.Fatalf("%d tables, and the file holds %d", len(known), len(file.Tables))
	}
	at := 0
	for _, table := range known {
		found := strings.Index(shippedTables[at:], `"`+table.Name+`": {`)
		if found < 0 {
			t.Fatalf("%s is out of the file's order", table.Name)
		}
		at += found
		if len(table.Columns) != len(file.Tables[table.Name]) {
			t.Errorf("%s has %d columns, and the file %d", table.Name, len(table.Columns), len(file.Tables[table.Name]))
		}
		for _, column := range table.Columns {
			if file.Tables[table.Name][column.Name] != column.Type {
				t.Errorf("%s.%s is %s", table.Name, column.Name, column.Type)
			}
		}
	}
	if names := known.Names(); names[0] != "AADSignInEventsBeta" || names[len(names)-1] != "UrlClickEvents" {
		t.Errorf("the first and last are %s and %s", names[0], names[len(names)-1])
	}
}

func TestEachCallGivesACopyOfItsOwn(t *testing.T) {
	first := DefenderTables()
	for index := range first {
		first[index].Columns[0] = Column{Name: "Mine", Type: "string"}
		first[index] = Table{Name: "Gone"}
	}
	second := DefenderTables()
	if process, _ := second.Get("DeviceProcessEvents"); process.Has("Mine") || len(process.Columns) == 0 {
		t.Error("a change to one copy's columns changed the next")
	}
	if !second.Has("EmailEvents") || second.Has("Gone") {
		t.Error("a table dropped from one copy is gone from the next")
	}
}

func TestTheSentinelTablesAreTheWorkspacesAndApartFromDefenders(t *testing.T) {
	known := SentinelTables()
	for _, name := range []string{
		"SecurityIncident", "SecurityAlert", "SigninLogs", "AADNonInteractiveUserSignInLogs",
		"AADServicePrincipalSignInLogs", "AuditLogs", "IdentityInfo", "SentinelHealth", "Usage", "OfficeActivity",
		"AzureActivity", "ThreatIntelIndicators", "BehaviorAnalytics", "Watchlist",
	} {
		table, _ := known.Get(name)
		generated, _ := table.Type("TimeGenerated")
		if kind, _ := table.Type("Type"); generated != "datetime" || kind != "string" {
			t.Errorf("%s: TimeGenerated is %q and Type %q", name, generated, kind)
		}
	}
	incident, _ := known.Get("SecurityIncident")
	if kind, _ := incident.Type("IncidentNumber"); kind != "int" {
		t.Errorf("SecurityIncident.IncidentNumber is %q", kind)
	}
	// The reference leaves TenantId off a few pages, and nothing here adds a column by hand.
	if alert, _ := known.Get("SecurityAlert"); !incident.Has("TenantId") || alert.Has("TenantId") {
		t.Error("TenantId is not where the reference has it")
	}
	// The workspace's own IdentityInfo, not Defender's: the two spell a column differently.
	if identity, _ := known.Get("IdentityInfo"); !identity.Has("AccountUPN") || identity.Has("AccountUpn") {
		t.Errorf("IdentityInfo's columns: %v", identity.ColumnNames())
	}
	for _, table := range known {
		for _, column := range table.Columns {
			if !columnTypes[column.Type] {
				t.Errorf("%s.%s has the type %s", table.Name, column.Name, column.Type)
			}
		}
	}
}

func TestEachCallGivesASentinelCopyOfItsOwn(t *testing.T) {
	first := SentinelTables()
	first[0].Columns[0] = Column{Name: "Mine", Type: "string"}
	if SentinelTables()[0].Has("Mine") {
		t.Error("a change to one copy's columns changed the next")
	}
}

func TestTablesWrittenAsListsOfColumnsAreRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tables.json")
	text := `{
		"$comment": "canonical dataset tables",
		"incidents": [
			{"name": "IncidentId", "type": "string"},
			{"name": "CreatedTime", "type": "datetime", "description": "a note is passed over"}
		],
		"Lookup": [{"name": "Value", "type": "string"}]
	}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := ReadTables(path)
	want := Tables{
		{Name: "incidents", Columns: []Column{{"IncidentId", "string"}, {"CreatedTime", "datetime"}}},
		{Name: "Lookup", Columns: []Column{{"Value", "string"}}},
	}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("read %+v, %v", found, err)
	}
}

func TestAListedTablesFileThatCannotBeUsedSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct{ document, message, hint string }{
		"empty":       {`{}`, " has no tables", tablesHint},
		"notes-only":  {`{"$schema": "x"}`, " has no tables", tablesHint},
		"map":         {`{"T": {"a": "string"}}`, ": table T is not a list of columns", tablesHint},
		"no-columns":  {`{"T": []}`, ": table T has no columns", ""},
		"text":        {`{"T": ["a"]}`, ": column 1 of table T is not a name and a type", "write each column as "},
		"no-type":     {`{"T": [{"name": "a"}]}`, ": column 1 of table T is not a name and a type", "write each column as "},
		"number-name": {`{"T": [{"name": "a", "type": "string"}, {"name": 2, "type": "string"}]}`, ": column 2 of table T is not a name and a type", "write"},
		"twice":       {`{"T": [{"name": "a", "type": "string"}, {"name": "a", "type": "long"}]}`, ": table T lists the column a twice", ""},
		"type":        {`{"T": [{"name": "a", "type": "varchar"}]}`, ": T.a has the type 'varchar', which Kusto does not have", "use one of bool"},
		"table-name":  {`{"My Table": [{"name": "a", "type": "string"}]}`, ": 'My Table' is not a table name Kusto takes", "use letters"},
		"column-name": {`{"T": [{"name": "1a", "type": "string"}]}`, ": '1a' is not a column name Kusto takes", "use letters"},
	} {
		t.Run(name, func(t *testing.T) {
			document, err := loadJSON(tc.document)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ParseTables(document, "mine.json")
			if !errs.Is(err, errs.Input) {
				t.Fatalf("no input error: %v", err)
			}
			if said := err.Error(); !strings.HasPrefix(said, "mine.json"+tc.message) {
				t.Errorf("said %q, want %q", said, tc.message)
			}
			if hint := errs.HintOf(err); !strings.HasPrefix(hint, tc.hint) || (tc.hint == "") != (hint == "") {
				t.Errorf("hint %q, want %q", hint, tc.hint)
			}
		})
	}
}

func TestTablesOfARepositorysOwnAreReadFromAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tables.json")
	text := `{"tables": {"MyTable": {"Timestamp": "datetime", "Detail": "string"}}}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := ReadTables(path)
	want := Tables{{Name: "MyTable", Columns: []Column{{"Timestamp", "datetime"}, {"Detail", "string"}}}}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("read %+v, %v", found, err)
	}
}

func TestATablesFileThatCannotBeUsedSaysWhy(t *testing.T) {
	object := func(pairs ...any) map[string]any {
		made := map[string]any{}
		for index := 0; index < len(pairs); index += 2 {
			made[pairs[index].(string)] = pairs[index+1]
		}
		return made
	}
	for name, tc := range map[string]struct {
		document any
		message  string
	}{
		"list":        {[]any{}, "has no tables"},
		"tables-list": {object("tables", []any{}), "has no tables"},
		"empty":       {object("tables", object("T", object())), "table T has no columns"},
		"columns-list": {object("tables", object("T", []any{"a"})),
			"table T has no columns"},
		"type":        {object("tables", object("T", object("a", "varchar"))), "T.a has the type 'varchar'"},
		"table-name":  {object("tables", object("My Table", object("a", "string"))), "'My Table' is not a table name"},
		"column-name": {object("tables", object("T", object("1a", "string"))), "'1a' is not a column name"},
		// What the Python's tests leave out: a type that is no text, written as Python
		// writes it, and nothing at all.
		"number":  {object("tables", object("T", object("a", 5))), "T.a has the type 5, which"},
		"null":    {object("tables", object("T", object("a", nil))), "T.a has the type None, which"},
		"true":    {object("tables", object("T", object("a", true))), "T.a has the type True, which"},
		"float":   {object("tables", object("T", object("a", 1.5))), "T.a has the type 1.5, which"},
		"nothing": {nil, "has no tables"},
		"text":    {"tables", "has no tables"},
		// The Python stops with a TypeError for a type that is a list or an object; here it
		// is one more type Kusto does not have.
		"nested": {object("tables", object("T", object("a", []any{"x", object("k", false)}))),
			"T.a has the type ['x', {'k': False}], which"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseTables(tc.document, "mine.json")
			if !errs.Is(err, errs.Input) {
				t.Fatalf("no input error: %v", err)
			}
			if said := err.Error(); !strings.Contains(said, tc.message) || !strings.HasPrefix(said, "mine.json") {
				t.Errorf("said %q, want %q", said, tc.message)
			}
		})
	}
}

// The columns are looked at before the name, as the Python does, so a table with both
// wrong is told of its columns.
func TestATablesColumnsAreCheckedBeforeItsName(t *testing.T) {
	document := yamltext.Ordered{{Key: "tables", Value: yamltext.Ordered{
		{Key: "Fine", Value: yamltext.Ordered{{Key: "a", Value: "string"}}},
		{Key: "My Table", Value: yamltext.Ordered{}},
	}}}
	_, err := ParseTables(document, "mine.json")
	if err == nil || err.Error() != "mine.json: table My Table has no columns" || errs.HintOf(err) != "" {
		t.Errorf("said %v (%q)", err, errs.HintOf(err))
	}
	_, err = ParseTables(map[string]any{"tables": map[string]any{"9": map[string]any{"a b": "x"}}}, "mine.json")
	if want := "mine.json: 'a b' is not a column name Kusto takes without quoting"; err == nil || err.Error() != want {
		t.Errorf("said %v, want %s", err, want)
	}
	if want := "use letters, digits and _, starting with a letter or _"; errs.HintOf(err) != want {
		t.Errorf("hint %q", errs.HintOf(err))
	}
	_, err = ParseTables("x", "mine.json")
	if want := `write {"tables": {"MyTable": {"Timestamp": "datetime", ...}}}, or ` +
		`{"MyTable": [{"name": "Timestamp", "type": "datetime"}, ...]}`; errs.HintOf(err) != want {
		t.Errorf("hint %q", errs.HintOf(err))
	}
}

func TestATablesFileThatIsNotJSONIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tables.json")
	if err := os.WriteFile(path, []byte("{tables"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ReadTables(path)
	want := path + " is not JSON: Expecting property name enclosed in double quotes: line 1 column 2 (char 1)"
	if !errs.Is(err, errs.Input) || err.Error() != want {
		t.Errorf("said %v, want %s", err, want)
	}
	_, err = ReadTables(filepath.Join(t.TempDir(), "none.json"))
	if !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), "cannot read ") {
		t.Errorf("a file that is not there: %v", err)
	}
}

func TestAWrongTypeIsToldTheTypesKustoHas(t *testing.T) {
	_, err := ParseTables(map[string]any{"tables": map[string]any{"T": map[string]any{"a": "text"}}}, "mine.json")
	want := "use one of bool, datetime, decimal, dynamic, guid, int, long, real, string, timespan"
	if errs.HintOf(err) != want || want != "use one of "+strings.Join(ColumnTypes, ", ") {
		t.Errorf("hint %q", errs.HintOf(err))
	}
}

// A table given twice keeps its first place and its last columns, as a Python dict does.
func TestATableGivenTwiceIsItsLast(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tables.json")
	text := `{"tables": {"A": {"x": "string"}, "B": {"y": "long", "y": "bool"}, "A": {"z": "bool"}}}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := ReadTables(path)
	want := Tables{{Name: "A", Columns: []Column{{"z", "bool"}}}, {Name: "B", Columns: []Column{{"y", "bool"}}}}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("read %+v, %v", found, err)
	}
	// And so does one a document read some other way holds twice.
	twice := yamltext.Ordered{{Key: "tables", Value: yamltext.Ordered{
		{Key: "A", Value: yamltext.Ordered{{Key: "x", Value: "string"}}},
		{Key: "B", Value: yamltext.Ordered{{Key: "y", Value: "bool"}}},
		{Key: "A", Value: yamltext.Ordered{{Key: "z", Value: "bool"}}},
	}}}
	if found, err := ParseTables(twice, "x"); err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("parsed %+v, %v", found, err)
	}
}

// A repository's tables go over the shipped ones as Python's dict union does: one of the
// same name replaces it where it is, and a new one comes last.
func TestARepositorysTablesGoOverTheShippedOnes(t *testing.T) {
	shipped := Tables{{Name: "A", Columns: []Column{{"x", "string"}}}, {Name: "B", Columns: []Column{{"y", "long"}}}}
	mine := Tables{{Name: "C", Columns: []Column{{"z", "bool"}}}, {Name: "A", Columns: []Column{{"w", "guid"}}}}
	merged := shipped.With(mine)
	want := Tables{{Name: "A", Columns: []Column{{"w", "guid"}}}, {Name: "B", Columns: []Column{{"y", "long"}}},
		{Name: "C", Columns: []Column{{"z", "bool"}}}}
	if !reflect.DeepEqual(merged, want) {
		t.Errorf("merged %+v", merged)
	}
	if kind, _ := shipped[0].Type("x"); kind != "string" || len(shipped) != 2 {
		t.Errorf("the shipped tables changed: %+v", shipped)
	}
	if merged.Has("D") || !merged.Has("C") {
		t.Error("Has")
	}
	if _, has := merged.Get("D"); has {
		t.Error("Get")
	}
	if kind, has := merged[0].Type("x"); has || kind != "" {
		t.Error("Type")
	}
	if names := merged.Names(); !reflect.DeepEqual(names, []string{"A", "B", "C"}) {
		t.Errorf("names %v", names)
	}
}

var fewTables = []string{"DeviceProcessEvents", "EmailEvents", "AlertInfo", "AlertEvidence"}

func TestTheTablesAQueryNamesAreFoundInOrder(t *testing.T) {
	query := "let mail = EmailEvents | where Subject has 'DeviceProcessEvents';\n" +
		"AlertInfo | join AlertEvidence on AlertId\n" +
		"| join (EmailEvents) on NetworkMessageId"
	if found := Referenced(query, fewTables); !reflect.DeepEqual(found, []string{"EmailEvents", "AlertInfo", "AlertEvidence"}) {
		t.Errorf("found %v", found)
	}
}

func TestATablesNameInAStringOrCommentIsNotTheTable(t *testing.T) {
	for name, hidden := range map[string]string{
		"single":           "'DeviceProcessEvents'",
		"double":           `"DeviceProcessEvents"`,
		"escaped":          `"a \" DeviceProcessEvents"`,
		"verbatim":         `@'C:\DeviceProcessEvents'`,
		"verbatim-doubled": `@"say ""DeviceProcessEvents"""`,
		"multi-line":       "```\nDeviceProcessEvents\n```",
		"comment":          "// DeviceProcessEvents",
		// And a verbatim string over lines, which the tables are found past and tokens are not.
		"verbatim-lines": "@'a\nDeviceProcessEvents'",
	} {
		t.Run(name, func(t *testing.T) {
			found := Referenced("EmailEvents | where x == "+hidden+"\n| take 1", fewTables)
			if !reflect.DeepEqual(found, []string{"EmailEvents"}) {
				t.Errorf("found %v", found)
			}
		})
	}
}

// What is not a string after all hides nothing.
func TestATablesNameAfterAStringThatNeverEndsIsFound(t *testing.T) {
	for _, query := range []string{
		"x == 'never ended\nEmailEvents", "``` never ended EmailEvents", "@ EmailEvents", "a / EmailEvents",
		"1EmailEvents", "$EmailEvents", "x.EmailEvents", "~~~EmailEvents~~~", "@'a''EmailEvents",
	} {
		if found := Referenced(query, fewTables); !reflect.DeepEqual(found, []string{"EmailEvents"}) {
			t.Errorf("%q: found %v", query, found)
		}
	}
	if found := Referenced("EmailEventsX xEmailEvents EmailEvents9 _EmailEvents", fewTables); found != nil {
		t.Errorf("found %v", found)
	}
}

func TestTheColumnsDefenderNeedsFollowTheTablesRead(t *testing.T) {
	for name, tc := range map[string]struct {
		query    string
		required []string
	}{
		"device":          {"DeviceProcessEvents | take 1", []string{"Timestamp", "DeviceId", "ReportId"}},
		"device-joined":   {"EmailEvents | join DeviceProcessEvents on x", []string{"Timestamp", "DeviceId", "ReportId"}},
		"alerts":          {"AlertInfo | join AlertEvidence on AlertId", []string{"Timestamp"}},
		"alert-and-email": {"AlertInfo | join EmailEvents on x", []string{"Timestamp", "ReportId"}},
		"email":           {"EmailEvents", []string{"Timestamp", "ReportId"}},
		"unknown":         {"MyTable | take 1", []string{"Timestamp", "ReportId"}},
	} {
		t.Run(name, func(t *testing.T) {
			if found := RequiredColumns(tc.query, fewTables); !reflect.DeepEqual(found, tc.required) {
				t.Errorf("found %v, want %v", found, tc.required)
			}
		})
	}
}

func TestATableNamesItsColumnsInTheOrderWritten(t *testing.T) {
	table, _ := DefenderTables().Get("DeviceProcessEvents")
	names := table.ColumnNames()
	if len(names) != len(table.Columns) || names[0] != table.Columns[0].Name || names[len(names)-1] != table.Columns[len(names)-1].Name {
		t.Errorf("names %v", names)
	}
	if found := (Table{Name: "Empty"}).ColumnNames(); len(found) != 0 {
		t.Errorf("names %v", found)
	}
}
