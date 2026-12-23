package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/copilot"
)

// The copilot commands: Microsoft 365 Copilot and Security Copilot agents, checked and
// their KQL tested here, and app packages listed and published in an organisation's
// catalog (cmd_copilot_apps.go).

// copilotCommand is copilot: validate, test and apps.
func copilotCommand(rt *Runtime) *cobra.Command {
	group := newGroup("copilot", "Copilot agents: check Microsoft 365 Copilot app packages and Security Copilot manifests "+
		"offline, test their KQL in the Kusto emulator, and list or publish apps in your organisation's catalog.")
	group.AddCommand(copilotValidate(rt), copilotTest(rt), copilotApps(rt))
	return group
}

var findingLevelColours = map[string]string{copilot.Fail: "red", copilot.Warn: "yellow"}

func copilotValidate(rt *Runtime) *cobra.Command {
	common := &Common{}
	var store bool
	short := "Check Copilot agents offline: Microsoft 365 Copilot app packages and the declarative agents, API plugins and " +
		"skills in them, Security Copilot manifests, and Security Store packages."
	command := &cobra.Command{
		Use:   "validate PATH...",
		Short: short,
		Long: short + "\n\n" +
			"Each path is a folder, a zip or a file, and is checked as what it turns out to be. A folder that is none of them " +
			"is searched for them, so a folder of agents is checked whole. An app package is checked against Microsoft's " +
			"schemas for the versions it declares (app manifest 1.19 to 1.31, declarative agent 1.6 to 1.9, API plugin 2.1 to " +
			"2.4) and the rules the schemas leave out: icon sizes, versions, the files it names. A Security Copilot manifest, " +
			"which has no published schema, is checked against the rules in Microsoft's reference; where Microsoft writes a " +
			"key two ways, either is taken and an INFO says which was found.\n\n" +
			"Each finding is a FAIL, a WARN or an INFO, with its file and the JSON path in it. Exits 3 when any is a FAIL.\n\n" +
			"PATH...: App packages (folders or zips), skill folders or zips, Security Copilot manifests, Security Store zips, " +
			"or folders holding any of them.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := unreadable("PATH...", args...); err != nil {
				return err
			}
			writePlainly(rt)
			found, err := copilot.Validate(args, store)
			if err != nil {
				return err
			}
			return showFindings(rt, output, found, store)
		},
	}
	command.Flags().BoolVar(&store, "store", false, "Add the store rules: Marketplace policy 1140.9 for Microsoft 365 Copilot, "+
		"the Security Store's review for Security Copilot.")
	common.AddTable(command, "", false)
	return command
}

// showFindings shows what a check found, and how many of each level: Attention when any is
// a Fail.
func showFindings(rt *Runtime, output render.Output, found []copilot.Finding, store bool) error {
	counts := map[string]int{}
	rows := make([][]render.Cell, len(found))
	records := make([]any, len(found))
	for index, finding := range found {
		counts[finding.Level]++
		level := render.Plain(finding.Level)
		if named, isColoured := findingLevelColours[finding.Level]; isColoured {
			level = render.Coloured(finding.Level, named)
		}
		rows[index] = []render.Cell{level, render.Plain(finding.File), render.Plain(or(finding.Path, "-")), render.Plain(finding.Rule),
			render.Plain(finding.Message)}
		records[index] = map[string]any{"level": finding.Level, "file": finding.File, "path": orNil(finding.Path),
			"rule": finding.Rule, "message": finding.Message}
	}
	if err := rt.Console.Emit(output, []string{"LEVEL", "FILE", "PATH", "RULE", "MESSAGE"}, rows, records); err != nil {
		return err
	}
	summary := make([]string, len(copilot.Levels))
	for index, level := range copilot.Levels {
		summary[index] = fmt.Sprintf("%d %s", counts[level], level)
	}
	with := "without"
	if store {
		with = "with"
	}
	rt.Console.Note("%s (%s the store rules)", strings.Join(summary, ", "), with)
	if copilot.Failed(found) {
		return Attention
	}
	return nil
}
