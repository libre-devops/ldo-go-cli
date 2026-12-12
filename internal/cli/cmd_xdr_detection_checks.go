package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

// xdr detections check: check custom detection rules offline, before they are deployed.
//
// Each continuous rule (frequency PT0S) is checked against the limits Defender runs a rule
// continuously within, and given Defender's lists of action types, each ActionType value a
// rule or hunt compares (detections.CheckFile); given exclusions, each is checked against
// the rules (detections.CheckExclusions). Nothing here signs in, reaches a tenant or needs
// the Kusto emulator: the files are only read.

func detectionsCheck(rt *Runtime) *cobra.Command {
	common := &Common{}
	var actionTypes, exclusions []string
	command := &cobra.Command{
		Use: "check [PATH]...",
		Short: "Check custom detection rules offline: each continuous rule against the limits Defender runs a rule " +
			"continuously within, the action types every rule compares, and the exclusions kept beside them.",
		Long: "Check custom detection rules offline: each continuous rule against the limits Defender runs a rule " +
			"continuously within, the action types every rule compares, and the exclusions kept beside them.\n\n" +
			"A continuous rule (frequency: PT0S, near real time) runs on each event as it arrives, so Defender runs one only " +
			"when its query works on one event at a time. Microsoft lists the limits, and each is checked here: one table " +
			"from its list, read first, as the Terraform module also requires (so no let before it); only the operators " +
			"where, extend, project, parse, parse-kv, project-away and project-rename, and the functions Azure Monitor's " +
			"transformations allow (so no summarize, join or union, and no has_any, has_all or in~, with what to write " +
			"instead); no comments; a regular expression written in the query as a quoted string, not verbatim (@\"...\"); " +
			"and not EmailEvents' LatestDeliveryLocation or LatestDeliveryAction.\n\n" +
			"With --action-types, each ActionType value a query compares (==, =~, in, startswith and the like) is checked " +
			"against Defender's list for the tables it reads, with the nearest listed value when it is not there: a rule " +
			"comparing a value Defender never writes can never fire, and its tests pass regardless. Microsoft lists action " +
			"types only in the portal's schema reference; XDRInternals publishes them as JSON at " +
			"https://xdrinternals.com/ActionTypeSchema-latest.json, and a file of your own in the same shape adds any it " +
			"lacks. A query that reads a table with no list (CloudAppEvents) is not checked for them. Hunt files can be " +
			"checked too: only this applies to them.\n\n" +
			"With --exclusions, each exclusion file is checked as it is written (kind, values, rules, reason and expires, " +
			"and optionally ticket and columns), and each exclusion against the rules checked: one past its date is an " +
			"error, since it is no longer applied, and one within 30 days of it a warning; so is naming a rule there is " +
			"not, or one that maps nothing of the exclusion's kind. Check the whole rules folder, so that every rule an " +
			"exclusion names is among those checked.\n\n" +
			"Each problem is placed at its line and column in its file. A rule on a schedule may use all of KQL. Nothing " +
			"signs in, and the Kusto emulator is not needed.\n\n" +
			"Exits 3 on a problem, so a build step can gate on it, e.g. " + brand.Command + " xdr detections check rules.\n\n" +
			"[PATH]...: Rule or hunt files, or folders of them, searched to any depth. Default: rules.",
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			for _, given := range []struct {
				name  string
				paths []string
			}{{"[PATH]...", args}, {"--action-types", actionTypes}, {"--exclusions", exclusions}} {
				if err := unreadable(given.name, given.paths...); err != nil {
					return err
				}
			}
			writePlainly(rt)
			return checkRules(rt, pathsOr(args, "rules"), actionTypes, exclusions, output)
		},
	}
	flags := command.Flags()
	flags.Var(namedList{&actionTypes, "FILE"}, "action-types", "A list of each table's action types, as XDRInternals publishes "+
		"them. Repeat it to add a file of your own.")
	flags.Var(namedList{&exclusions, "PATH"}, "exclusions", "Exclusion files, or folders of them, checked against the rules. "+
		"Repeatable.")
	common.AddTable(command, "", false)
	return command
}

// checkRules checks the rule and hunt files paths name, their action types against the
// lists in actionTypes when there are any, and the exclusions the paths in exclusions
// hold against them, and shows each problem: Attention when one is an error.
func checkRules(rt *Runtime, paths, actionTypes, exclusions []string, output render.Output) error {
	rulePaths, err := detections.FindRules(paths, "")
	if err != nil {
		return err
	}
	if len(rulePaths) == 0 {
		return errs.Inputf("there are no rule files to check").WithHint("name rule files or a folder")
	}
	// No list at all leaves action types unchecked; a list that names nothing checks them.
	var listed detections.ActionTypes
	if len(actionTypes) > 0 {
		if listed, err = detections.ReadActionTypes(actionTypes); err != nil {
			return err
		}
		if listed == nil {
			listed = detections.ActionTypes{}
		}
	}
	var found []fileNote
	rules := make([]detections.RuleFile, len(rulePaths))
	running := 0
	for index, path := range rulePaths {
		result := detections.CheckFile(path, listed)
		found = append(found, notesOf(result.Path, result.Notes)...)
		rules[index] = detections.RuleFile{Path: result.Path, Spec: result.Spec}
		if result.Continuous {
			running++
		}
	}
	counted := fmt.Sprintf("%d rule file(s), %d continuous", len(rules), running)
	if len(exclusions) > 0 {
		files, err := detections.FindRules(exclusions, "exclusion files")
		if err != nil {
			return err
		}
		loaded := detections.ReadExclusions(files)
		// The day is UTC's, as the Python's is, whatever this machine's zone.
		for _, problems := range [][]detections.FileNote{loaded.Notes, detections.CheckExclusions(loaded, rules, rt.Clock().UTC())} {
			for _, problem := range problems {
				found = append(found, fileNote{file: problem.Path, note: problem.Note})
			}
		}
		counted += fmt.Sprintf(", %d exclusion(s) in %d file(s)", len(loaded.Exclusions), loaded.Files)
	}
	failures, _, err := checkTable(rt, found, len(rules), output, counted)
	if err != nil {
		return err
	}
	if failures > 0 {
		return Attention
	}
	return nil
}
