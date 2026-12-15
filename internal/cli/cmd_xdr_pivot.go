package cli

// Pivoting on an indicator: where an address, a file's hash or a user has been seen.

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/timewindow"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/xdr"
)

// pivotWindow is how far back a pivot looks unless told: every table is read once, and a
// week of them is kinder to the tenant's hunting quota than all Advanced Hunting keeps.
const pivotWindow = 7 * 24 * time.Hour

// pivotListed is the most indicators a note lists by name.
const pivotListed = 10

func xdrPivot(rt *Runtime) *cobra.Command {
	common := &Common{}
	names := &NameFlags{}
	window := &TimeFlags{}
	var tables []string
	var endpoint, showQuery bool
	command := &cobra.Command{
		Use:   "pivot KIND [INDICATORS]...",
		Short: "Where an indicator has been seen: each table and column, how often, first and last.",
		Long: "Where an indicator has been seen: each table and column, how often, first and last.\n\n" +
			"One Advanced Hunting query over every Defender XDR table with a column for the kind: an address in " +
			"RemoteIP, IPAddress, SenderIPv4 and the rest, a hash in SHA256 and InitiatingProcessSHA256, a user in " +
			"AccountUpn. Give several indicators, or a file of them, to sweep a list. The default is the last 7 days; " +
			"Advanced Hunting keeps 30.\n\n" +
			"An IPv4 address is also looked for as IPv6 writes it (::ffff:203.0.113.7), which device events hold. " +
			"Hashes and users match whatever their case. A table or column the tenant does not have is skipped and " +
			`named, so "not seen" is never said of somewhere that was not searched. Through Graph like 'xdr hunt', or ` +
			"--endpoint for the device tables alone.\n\n" +
			"KIND: What the indicators are: ip, hash (MD5, SHA-1 or SHA-256, told apart by length) or user (a user " +
			"principal name).\n\n" +
			`INDICATORS: The indicators: "a,b,c", several arguments, or - to read stdin.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			kind := args[0]
			if !slices.Contains(xdr.PivotKinds(), kind) {
				return Usagef("KIND", "%q is not one of %s", kind, strings.Join(xdr.PivotKinds(), ", "))
			}
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			wanted, err := names.Names(rt, args[1:], "indicators")
			if err != nil {
				return err
			}
			span, err := window.Window(rt, func(now time.Time) timewindow.Window { return timewindow.Last(pivotWindow, now) })
			if err != nil {
				return err
			}
			planned, err := xdr.PlanPivot(kind, wanted, pivotTables(), span, util.SplitNames(tables), endpoint)
			if err != nil {
				return err
			}
			if showQuery {
				rt.Console.Println(planned.Query())
				return nil
			}
			return runPivot(rt, common, planned, endpoint, output)
		},
	}
	names.Add(command)
	command.Flags().StringArrayVar(&tables, "table", nil, "Only these tables. Comma-separated or repeated. Default: every table "+
		"with a column for the kind.")
	window.Add(command)
	command.Flags().BoolVar(&endpoint, "endpoint", false, endpointHelp)
	command.Flags().BoolVar(&showQuery, "show-query", false, "Print the KQL instead of running it.")
	common.AddOutput(command, true)
	return command
}

// pivotTables is the tables a pivot may search: the Defender XDR tables the tool ships,
// each with its columns in order.
func pivotTables() []xdr.PivotTable {
	shipped := detections.DefenderTables()
	tables := make([]xdr.PivotTable, len(shipped))
	for index, table := range shipped {
		columns := make([]xdr.PivotColumn, len(table.Columns))
		for at, column := range table.Columns {
			columns[at] = xdr.PivotColumn{Name: column.Name, Type: column.Type}
		}
		tables[index] = xdr.PivotTable{Name: table.Name, Columns: columns}
	}
	return tables
}

// runPivot runs the plan's query, through Graph or Defender for Endpoint's API, and
// writes the sightings, then what was searched and what was not.
func runPivot(rt *Runtime, common *Common, planned xdr.PivotPlan, endpoint bool, output render.Output) error {
	profile, err := rt.Profile(common.Profile)
	if err != nil {
		return err
	}
	result, err := huntWith(rt, profile, planned.Query(), endpoint)
	if err != nil {
		return err
	}
	found := xdr.ReadPivot(planned, result)
	if len(found.Searched) == 0 {
		return errs.NotFoundf("none of the tables to search are in this tenant: %s", strings.Join(pivotPlanned(planned), ", ")).
			WithHint("name a table it has with --table, or check the profile is for the right tenant")
	}
	rows, records := pivotRows(found.Sightings)
	if err := rt.Console.Emit(output, []string{"INDICATOR", "TABLE", "COLUMN", "EVENTS", "FIRST SEEN", "LAST SEEN"}, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%s", pivotSummary(planned, found, profile.Name))
	for _, line := range pivotNotes(planned, found) {
		rt.Console.Note("%s", line)
	}
	for _, warning := range pivotWarnings(found, planned.Window, rt.Clock()) {
		rt.Console.Warn("%s", warning)
	}
	return nil
}

// pivotPlanned is the tables the plan would search, in its order.
func pivotPlanned(planned xdr.PivotPlan) []string {
	tables := make([]string, len(planned.Searches))
	for index, search := range planned.Searches {
		tables[index] = search.Table
	}
	return tables
}

// pivotRows is each sighting as a row of the table, and as a record for scripts: times in
// local time for people, and in UTC for scripts.
func pivotRows(sightings []xdr.Sighting) ([][]render.Cell, []any) {
	rows := make([][]render.Cell, len(sightings))
	records := []any{}
	for index, sighting := range sightings {
		rows[index] = render.Cells(sighting.Indicator, sighting.Table, sighting.Column, strconv.Itoa(sighting.Events),
			render.Moment(sighting.FirstSeen), render.Moment(sighting.LastSeen))
		records = append(records, map[string]any{"indicator": sighting.Indicator, "kind": sighting.Kind, "table": sighting.Table,
			"column": sighting.Column, "events": sighting.Events, "first_seen": render.ISO(sighting.FirstSeen),
			"last_seen": render.ISO(sighting.LastSeen)})
	}
	return rows, records
}

// pivotSummary is what was looked for, where, and how much of it was found.
func pivotSummary(planned xdr.PivotPlan, found xdr.PivotFound, profile string) string {
	columns := 0
	for _, search := range found.Searched {
		columns += len(search.Columns) + len(search.Lists)
	}
	seen := len(planned.Indicators) - len(found.NotSeen)
	return strconv.Itoa(seen) + " of " + strconv.Itoa(len(planned.Indicators)) + " indicator(s) seen, " + planned.Window.Label +
		": searched " + strconv.Itoa(columns) + " column(s) in " + strconv.Itoa(len(found.Searched)) + " table(s) (profile " + profile + ")"
}

// pivotNotes are what a person reads beside the sightings: the indicators seen nowhere,
// and the tables that were not searched because they are not there to search.
func pivotNotes(planned xdr.PivotPlan, found xdr.PivotFound) []string {
	var notes []string
	if len(found.NotSeen) > 0 {
		notes = append(notes, "not seen: "+pivotFirstFew(found.NotSeen))
	}
	if len(planned.LeftOut) > 0 {
		notes = append(notes, strconv.Itoa(len(planned.LeftOut))+" table(s) left out, since the Defender for Endpoint API has the "+
			"device tables only: "+strings.Join(planned.LeftOut, ", "))
	}
	if len(found.MissingTables) > 0 {
		notes = append(notes, "not in this tenant, so not searched: "+strings.Join(found.MissingTables, ", "))
	}
	return notes
}

// pivotWarnings are what may have hidden a sighting: columns the tenant's tables lack, and
// time outside what Advanced Hunting keeps.
func pivotWarnings(found xdr.PivotFound, window timewindow.Window, now time.Time) []string {
	var warnings []string
	if len(found.MissingColumns) > 0 {
		warnings = append(warnings, "not in this tenant's tables, so not searched: "+strings.Join(found.MissingColumns, ", "))
	}
	if xdr.OutsideRetention(window, now) {
		warnings = append(warnings, "Advanced Hunting keeps 30 days of events, so nothing older is here")
	}
	return warnings
}

// pivotFirstFew is the first few of values, and how many more there are.
func pivotFirstFew(values []string) string {
	if more := len(values) - pivotListed; more > 0 {
		return strings.Join(values[:pivotListed], ", ") + " and " + strconv.Itoa(more) + " more"
	}
	return strings.Join(values, ", ")
}
