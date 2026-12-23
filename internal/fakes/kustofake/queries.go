package kustofake

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

// Query is a Copilot agent's query, with one input, and QueryTables the table it runs on.
const (
	Query = `incidents
| where Status != "Closed"
| where CreatedTime > ago({{LookbackHours}}h)
| summarize Open = count() by Severity
`

	QueryTables = `{"incidents": [
  {"name": "IncidentId", "type": "string"},
  {"name": "Severity", "type": "string"},
  {"name": "Status", "type": "string"},
  {"name": "CreatedTime", "type": "datetime"}
]}`
)

// QueryTests is the tests of Query.
const QueryTests = `cases:
  - name: Open incidents by severity
    inputs: {LookbackHours: 24}
    expect: rows
    count: 1
    columns: [Severity, Open]
    output:
      - {Severity: High, Open: 2}
    rows:
      incidents:
        - {IncidentId: "1", Severity: High, Status: New, CreatedTime: -6h}
        - {IncidentId: "2", Severity: High, Status: Active, CreatedTime: -3h}
        - {IncidentId: "3", Severity: High, Status: Closed, CreatedTime: -9h}
  - name: Closed incidents alone make an empty queue
    inputs: {LookbackHours: 24}
    expect: no_rows
    rows:
      incidents:
        - {IncidentId: "3", Severity: High, Status: Closed, CreatedTime: -9h}
`

// OpenIncidents is what the query WriteQueries writes returns: open incidents counted by
// severity (the look-back is not applied).
func OpenIncidents(_ string, tables Tables) httpfake.Reply {
	order := []string{}
	counts := map[string]int{}
	for _, row := range tables["incidents"] {
		if row["Status"] == "Closed" {
			continue
		}
		severity := text(row, "Severity", "None")
		if counts[severity] == 0 {
			order = append(order, severity)
		}
		counts[severity]++
	}
	rows := make([][]any, len(order))
	for index, severity := range order {
		rows[index] = []any{severity, counts[severity]}
	}
	return Result([]string{"Severity", "Open"}, rows)
}

// Queries is where WriteQueries wrote a Copilot agent's query, its tests and its tables.
type Queries struct {
	Folder string
	Tests  string
	Tables string
}

// WriteQueries writes a Copilot agent's query as a .kql file, its tests and its tables
// under folder: QueryTests, unless tests gives others.
func WriteQueries(t testing.TB, folder, tests string) Queries {
	t.Helper()
	written := Queries{filepath.Join(folder, "queries"), filepath.Join(folder, "tests"), filepath.Join(folder, "tables.json")}
	if tests == "" {
		tests = QueryTests
	}
	write(t, filepath.Join(written.Folder, "open-incidents.kql"), Query)
	write(t, filepath.Join(written.Tests, "open-incidents.yaml"), tests)
	if err := os.WriteFile(written.Tables, []byte(QueryTables), 0o600); err != nil {
		t.Fatal(err)
	}
	return written
}
