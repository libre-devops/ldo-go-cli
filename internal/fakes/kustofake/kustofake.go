// Package kustofake is a fake Kusto emulator, and a small set of rules with their tests
// to run in it.
//
// No KQL runs here: the fake keeps the rows loaded into it, and answers each query with a
// function a test gives it, of the query and those rows. OfficePowershell stands in for
// the rule WriteSuite writes, and RareParents for the hunt WriteHunts writes.
package kustofake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

const (
	// Engine is where the fake emulator is said to answer.
	Engine = "http://localhost:8080"
	// Version is the version the fake says it is.
	Version = "2026.12.07.1625"
)

var (
	// Office is the Office applications OfficePowershell looks for as a parent.
	Office = []string{"winword.exe", "excel.exe", "powerpnt.exe", "outlook.exe"}
	// Columns are the columns OfficePowershell returns.
	Columns = []string{"Timestamp", "ReportId", "DeviceId", "DeviceName", "FileName", "ProcessCommandLine"}
)

// Tables is the rows loaded into the fake, by table.
type Tables map[string][]map[string]any

// Answer answers a query, given the rows loaded: Result for the table it returns, or any
// other reply (KustoError, a connection error, a reply of the test's own).
type Answer func(query string, tables Tables) httpfake.Reply

// Result is a v1 REST answer holding one table.
func Result(columns []string, rows [][]any) httpfake.Reply {
	listed := make([]any, len(columns))
	for index, column := range columns {
		listed[index] = map[string]any{"ColumnName": column, "DataType": "String"}
	}
	held := make([]any, len(rows))
	for index, row := range rows {
		held[index] = row
	}
	table := map[string]any{"TableName": "Table_0", "Columns": listed, "Rows": held}
	return httpfake.JSON(map[string]any{"Tables": []any{table}})
}

// KustoError is a 400 as Kusto sends one: the reason in the innermost innererror.
func KustoError(code, message string) httpfake.Reply {
	return kustoError(code, message, "Semantic error: "+code+": "+message)
}

// KustoErrorAt is KustoError for a syntax error, whose line and position are only in its
// @message.
func KustoErrorAt(code, message string, line, position int) httpfake.Reply {
	return kustoError(code, message, fmt.Sprintf("Semantic error: %s: %s [line:position=%d:%d]", code, message, line, position))
}

func kustoError(code, message, full string) httpfake.Reply {
	inner := map[string]any{"code": code, "message": message, "@message": full, "@errorCode": code}
	outer := map[string]any{
		"code":       "General_BadRequest",
		"message":    "Request is invalid and cannot be executed.",
		"@message":   "Request is invalid and cannot be processed: " + full,
		"innererror": inner,
	}
	return httpfake.Status(http.StatusBadRequest, map[string]any{"error": outer})
}

// OfficePowershell is what the rule WriteSuite writes returns: PowerShell an Office
// application started.
func OfficePowershell(_ string, tables Tables) httpfake.Reply {
	rows := [][]any{}
	for _, row := range tables["DeviceProcessEvents"] {
		parent := strings.ToLower(text(row, "InitiatingProcessFileName", ""))
		if slices.Contains(Office, parent) && row["FileName"] == "powershell.exe" {
			found := make([]any, len(Columns))
			for index, column := range Columns {
				found[index] = row[column]
			}
			rows = append(rows, found)
		}
	}
	return Result(Columns, rows)
}

// text is a row's value for column as text, and missing when it has none.
func text(row map[string]any, column, missing string) string {
	held, has := row[column]
	if !has {
		return missing
	}
	if held == nil {
		return "None"
	}
	return fmt.Sprint(held)
}

// Call is one command or query the fake received: the database it ran in, and its text.
type Call struct {
	Database string
	Text     string
}

type refusal struct {
	start string
	reply httpfake.Reply
}

// Fake answers the emulator's REST API: management commands, which it records (and the
// rows .ingest inline loads, which it keeps), and queries, by Answer.
type Fake struct {
	Answer   Answer
	Commands []Call
	Queries  []Call
	Tables   Tables
	refused  []refusal
}

// New is a fake emulator answering queries with answer: OfficePowershell when it is nil.
func New(answer Answer) *Fake {
	if answer == nil {
		answer = OfficePowershell
	}
	return &Fake{Answer: answer, Tables: Tables{}}
}

// Refuse gives reply to every command that starts with start, instead of answering it.
func (f *Fake) Refuse(start string, reply httpfake.Reply) {
	f.refused = append(f.refused, refusal{start, reply})
}

// Handler answers one request, as the emulator would. Anything but a command or a query
// is a test's mistake, and panics.
func (f *Fake) Handler(request *http.Request) httpfake.Reply {
	var body struct {
		Database string `json:"db"`
		Text     string `json:"csl"`
	}
	data, _ := io.ReadAll(request.Body)
	if err := json.Unmarshal(data, &body); err != nil {
		panic(fmt.Sprintf("the request to %s holds no JSON: %v", request.URL, err))
	}
	switch request.URL.Path {
	case "/v1/rest/mgmt":
		return f.command(body.Database, body.Text)
	case "/v1/rest/query":
		f.Queries = append(f.Queries, Call{body.Database, body.Text})
		return f.Answer(body.Text, f.Tables)
	}
	panic(fmt.Sprintf("unexpected request %s", request.URL))
}

func (f *Fake) command(database, text string) httpfake.Reply {
	f.Commands = append(f.Commands, Call{database, text})
	for _, refused := range f.refused {
		if strings.HasPrefix(text, refused.start) {
			return refused.reply
		}
	}
	switch {
	case text == ".show version":
		return Result([]string{"BuildVersion", "ProductVersion"}, [][]any{{"1.0.9837", Version}})
	case strings.HasPrefix(text, ".ingest inline into table "):
		head, data, _ := strings.Cut(text, " <| ")
		table := strings.Fields(head)[4]
		f.Tables[table] = append(f.Tables[table], rows(data)...)
	case strings.HasPrefix(text, ".clear table "):
		delete(f.Tables, strings.Fields(text)[2])
	}
	return Result([]string{"Result"}, nil)
}

// rows is the row each line of data holds, as multijson gives them: numbers are kept as
// written, so a row is answered back as it was loaded.
func rows(data string) []map[string]any {
	var loaded []map[string]any
	for _, line := range splitLines(data) {
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.UseNumber()
		var row map[string]any
		if err := decoder.Decode(&row); err != nil {
			panic(fmt.Sprintf("a line loaded is not a JSON object: %v: %s", err, line))
		}
		loaded = append(loaded, row)
	}
	return loaded
}

// splitLines is text's lines, split at every line break Python's str.splitlines knows,
// with no empty line after a final break.
func splitLines(text string) []string {
	var lines []string
	chars := []rune(text)
	start := 0
	for index := 0; index < len(chars); index++ {
		if !isLineBreak(chars[index]) {
			continue
		}
		lines = append(lines, string(chars[start:index]))
		if chars[index] == '\r' && index+1 < len(chars) && chars[index+1] == '\n' {
			index++
		}
		start = index + 1
	}
	if start < len(chars) {
		lines = append(lines, string(chars[start:]))
	}
	return lines
}

// isLineBreak reports whether char ends a line for Python's str.splitlines: a line feed,
// a carriage return, the separators before the space, and Unicode's own line breaks.
func isLineBreak(char rune) bool {
	switch char {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// Rule is a detection rule, as terraform-msgraph-xdr-custom-detection-rules lays one out.
const Rule = `# yaml-language-server: $schema=../../schema/custom-detection.schema.json
display_name: Office application spawns encoded PowerShell
frequency: PT1H
query: |
  DeviceProcessEvents
  | where InitiatingProcessFileName in~ ("winword.exe", "excel.exe")
  | where FileName == "powershell.exe"
  | project Timestamp, ReportId, DeviceId, DeviceName, FileName, ProcessCommandLine
alert:
  severity: high
  custom_details:
    CommandLine: ProcessCommandLine
  entity_mappings:
    hosts:
      - device_id_column: DeviceId
        name_column: DeviceName
`

// Tests is the tests of Rule.
const Tests = `cases:
  - name: Word launches PowerShell
    description: The phishing pattern the rule is for.
    expect: alert
    count: 1
    rows:
      DeviceProcessEvents:
        - Timestamp: -10m
          ReportId: 101
          DeviceId: device-1
          DeviceName: finance-pc-07
          InitiatingProcessFileName: WINWORD.EXE
          FileName: powershell.exe
          ProcessCommandLine: powershell.exe -enc SQBFAFgA
  - name: An admin runs PowerShell from a terminal
    expect: no_alert
    rows:
      DeviceProcessEvents:
        - Timestamp: -5m
          ReportId: 102
          DeviceId: device-2
          InitiatingProcessFileName: WindowsTerminal.exe
          FileName: powershell.exe
`

// WriteSuite writes a rules folder and a tests folder under folder, holding one rule and
// its tests, each in an endpoint folder, and returns the two folders: Rule and Tests are
// the texts to give for the ones the fake answers.
func WriteSuite(t testing.TB, folder, rule, tests string) (rulesFolder, testsFolder string) {
	t.Helper()
	rulesFolder, testsFolder = filepath.Join(folder, "rules"), filepath.Join(folder, "tests")
	write(t, filepath.Join(rulesFolder, "endpoint", "office-powershell.yaml"), rule)
	write(t, filepath.Join(testsFolder, "endpoint", "office-powershell.yaml"), tests)
	return rulesFolder, testsFolder
}

// Hunt is a hunting query kept as a file.
const Hunt = `title: Shells started by rare parents
question: Which processes start a shell that almost nothing else in the estate does?
query: |
  DeviceProcessEvents
  | where FileName in~ ("cmd.exe", "powershell.exe")
  | summarize Devices = dcount(DeviceId) by InitiatingProcessFileName
  | where Devices <= 2
`

// HuntTests is the tests of Hunt.
const HuntTests = `cases:
  - name: A parent seen on one device
    expect: rows
    count: 1
    columns: [InitiatingProcessFileName, Devices]
    rows:
      DeviceProcessEvents:
        - Timestamp: -1h
          DeviceId: device-1
          InitiatingProcessFileName: updater.exe
          FileName: cmd.exe
  - name: Nothing starts a shell
    expect: no_rows
    rows:
      DeviceProcessEvents:
        - Timestamp: -1h
          DeviceId: device-1
          InitiatingProcessFileName: explorer.exe
          FileName: notepad.exe
`

// RareParents is what the hunt WriteHunts writes returns: each process that started a
// shell on two devices or fewer, with on how many.
func RareParents(_ string, tables Tables) httpfake.Reply {
	var parents []string
	devices := map[string]map[string]bool{}
	for _, row := range tables["DeviceProcessEvents"] {
		shell := strings.ToLower(text(row, "FileName", ""))
		if shell != "cmd.exe" && shell != "powershell.exe" {
			continue
		}
		parent := text(row, "InitiatingProcessFileName", "None")
		if devices[parent] == nil {
			parents = append(parents, parent)
			devices[parent] = map[string]bool{}
		}
		devices[parent][text(row, "DeviceId", "None")] = true
	}
	rows := [][]any{}
	for _, parent := range parents {
		if seen := len(devices[parent]); seen <= 2 {
			rows = append(rows, []any{parent, seen})
		}
	}
	return Result([]string{"InitiatingProcessFileName", "Devices"}, rows)
}

// WriteHunts writes a hunts folder and a tests folder under folder, holding one hunt and
// its tests, each in an endpoint folder, and returns the hunts folder and the tests
// folder the hunts' tests folder is in: Hunt and HuntTests are the texts to give for the
// ones the fake answers.
func WriteHunts(t testing.TB, folder, hunt, tests string) (huntsFolder, testsFolder string) {
	t.Helper()
	huntsFolder, testsFolder = filepath.Join(folder, "hunts"), filepath.Join(folder, "tests")
	write(t, filepath.Join(huntsFolder, "endpoint", "rare-parent-of-shell.yaml"), hunt)
	write(t, filepath.Join(testsFolder, "hunts", "endpoint", "rare-parent-of-shell.yaml"), tests)
	return huntsFolder, testsFolder
}

// write writes text to a new file at path, in a new folder: one already there is a test's
// mistake, as it is for the Python's.
func write(t testing.TB, path, text string) {
	t.Helper()
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Fatalf("%s is already there", filepath.Dir(path))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
