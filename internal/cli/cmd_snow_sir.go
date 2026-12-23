package cli

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/servicenow"
	"github.com/libre-devops/ldo-go-cli/internal/servicenow/securityincidents"
)

// snow sir: security incidents (Security Incident Response). Their fields and choices as
// the instance defines them, the incidents themselves, and raising one.
//
// raise changes nothing without --write. An open security incident with the same short
// description already is left alone, so running it twice raises one.

// defaultShown is how much of a field's default the fields table shows, in characters.
const defaultShown = 40

func snowSIRCommand(rt *Runtime) *cobra.Command {
	group := newGroup("sir", "Security incidents: their fields and choices, the open ones, and raising one.")
	group.AddCommand(sirFieldsCommand(rt), sirChoicesCommand(rt), sirListCommand(rt), sirRaiseCommand(rt))
	return group
}

// snowOutput gives cmd -o and ServiceNow's own -p. A list command also gets --sort and
// --unique.
func snowOutput(cmd *cobra.Command, common *Common, list bool) {
	common.AddOutput(cmd, list)
	cmd.Flags().Lookup("profile").Usage = snowProfileHelp
}

func sirFieldsCommand(rt *Runtime) *cobra.Command {
	var common Common
	var settable bool
	command := &cobra.Command{
		Use:   "fields [SEARCH]",
		Short: "List every field a security incident has, as this instance defines it.",
		Long: "List every field a security incident has, as this instance defines it, or those with SEARCH in their name or " +
			"label, e.g. 'impact'.\n\n" +
			"Each field's type, the table that adds it (sn_si_incident, or sm_order and task, which it extends), the table a " +
			"reference points into, whether raise can set it, its default, and how many choices it has. -o json gives the " +
			"choices too; snow sir choices lists them. Reading the dictionary takes admin, or a role that may read " +
			"sys_dictionary.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			client, _, err := rt.SnowSecurityIncidents(common.Profile)
			if err != nil {
				return err
			}
			all, err := client.Fields(rt.Ctx())
			if err != nil {
				return err
			}
			wanted := strings.ToLower(strings.Join(args, ""))
			var found []securityincidents.Field
			for _, one := range all {
				named := strings.Contains(one.Name, wanted) || strings.Contains(strings.ToLower(one.Label), wanted)
				if named && (one.Settable() || !settable) {
					found = append(found, one)
				}
			}
			return showSIRFields(rt, output, found)
		},
	}
	command.Flags().BoolVar(&settable, "settable", false, "Only the fields raise can set.")
	snowOutput(command, &common, true)
	return command
}

func showSIRFields(rt *Runtime, output render.Output, found []securityincidents.Field) error {
	rows := make([][]render.Cell, len(found))
	records := make([]any, len(found))
	for index, one := range found {
		rows[index], records[index] = sirFieldRow(one), one.Record()
	}
	headers := []string{"FIELD", "LABEL", "TYPE", "DEFINED ON", "REFERENCE", "SETTABLE", "DEFAULT", "CHOICES"}
	if err := rt.Console.Emit(output, headers, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d field(s)", len(found))
	return nil
}

func sirFieldRow(one securityincidents.Field) []render.Cell {
	settable := render.Coloured("no", "bright_black")
	if one.Settable() {
		settable = render.Coloured("yes", "green")
	}
	shown := one.Default
	if strings.HasPrefix(shown, "javascript:") {
		shown = "(script)"
	} else if characters := []rune(shown); len(characters) > defaultShown {
		shown = string(characters[:defaultShown])
	}
	choices := ""
	if len(one.Choices) > 0 {
		choices = strconv.Itoa(len(one.Choices)) + " (" + one.ChoiceKind() + ")"
	}
	return []render.Cell{render.Plain(one.Name), render.Plain(one.Label), render.Plain(one.Kind), render.Plain(one.Table),
		render.Plain(one.Reference), settable, render.Plain(shown), render.Plain(choices)}
}

func sirChoicesCommand(rt *Runtime) *cobra.Command {
	var common Common
	command := &cobra.Command{
		Use: "choices [FIELD]",
		Short: "List the choices of a security incident's fields: the value stored and the label shown, and for a subcategory " +
			"the category it belongs to.",
		Long: "List the choices of a security incident's fields: the value stored and the label shown, and for a subcategory " +
			"the category it belongs to. FIELD is one field, e.g. 'category'; without it, every field with choices.\n\n" +
			"raise takes a choice by its value or its label, and a label such as '1 - High' by 'High' alone.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			client, _, err := rt.SnowSecurityIncidents(common.Profile)
			if err != nil {
				return err
			}
			all, err := client.Fields(rt.Ctx())
			if err != nil {
				return err
			}
			var found []securityincidents.Field
			for _, one := range all {
				if len(one.Choices) > 0 {
					found = append(found, one)
				}
			}
			if len(args) == 1 {
				one, err := fieldWithChoices(found, args[0])
				if err != nil {
					return err
				}
				found = []securityincidents.Field{one}
			}
			return showSIRChoices(rt, output, found)
		},
	}
	snowOutput(command, &common, true)
	return command
}

func showSIRChoices(rt *Runtime, output render.Output, found []securityincidents.Field) error {
	var rows [][]render.Cell
	records := []any{}
	for _, one := range found {
		for _, offered := range one.Choices {
			rows = append(rows, render.Cells(one.Name, offered.Value, offered.Label, offered.DependsOn))
			records = append(records, map[string]any{"field": one.Name, "value": offered.Value, "label": offered.Label,
				"depends_on": orNil(offered.DependsOn)})
		}
	}
	if err := rt.Console.Emit(output, []string{"FIELD", "VALUE", "LABEL", "DEPENDS ON"}, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d choice(s)", len(rows))
	return nil
}

// fieldWithChoices is the field called name, among those with choices.
func fieldWithChoices(found []securityincidents.Field, name string) (securityincidents.Field, error) {
	names := make([]string, len(found))
	for index, one := range found {
		if one.Name == name {
			return one, nil
		}
		names[index] = one.Name
	}
	meant := ""
	if near, close := util.Closest(name, names); close {
		meant = "did you mean " + util.PythonRepr(near) + "? "
	}
	return securityincidents.Field{}, errs.Inputf("a security incident has no field %s with choices", util.PythonRepr(name)).
		WithHint("%s%s lists every field that has some", meant, brand.Suggest("snow sir choices"))
}

func sirListCommand(rt *Runtime) *cobra.Command {
	var common Common
	var asked securityincidents.Listing
	command := &cobra.Command{
		Use:   "list",
		Short: "List security incidents, newest first: the open ones, unless --all.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := positive(cmd, "limit", asked.Limit); err != nil {
				return err
			}
			client, _, err := rt.SnowSecurityIncidents(common.Profile)
			if err != nil {
				return err
			}
			found, err := client.SecurityIncidents(rt.Ctx(), asked)
			if err != nil {
				return err
			}
			return showSecurityIncidents(rt, output, found, asked.Limit)
		},
	}
	flags := command.Flags()
	flags.BoolVar(&asked.All, "all", false, "Closed and cancelled ones too, not only open ones.")
	flags.BoolVar(&asked.Mine, "mine", false, "Only those assigned to you.")
	flags.StringVarP(&asked.Query, "query", "q", "", "A ServiceNow encoded query to narrow them, e.g. 'severity=1'.")
	flags.IntVar(&asked.Limit, "limit", 100, "The most to list.")
	snowOutput(command, &common, true)
	return command
}

func showSecurityIncidents(rt *Runtime, output render.Output, found []securityincidents.SecurityIncident, limit int) error {
	rows := make([][]render.Cell, len(found))
	records := make([]any, len(found))
	for index, one := range found {
		rows[index] = render.Cells(one.Number, one.ShortDescription, one.State, one.Severity, one.Priority, one.Risk, one.Category,
			one.AssignmentGroup, one.AssignedTo, one.OpenedAt)
		records[index] = one.Record()
	}
	headers := []string{"NUMBER", "SHORT DESCRIPTION", "STATE", "SEVERITY", "PRIORITY", "RISK", "CATEGORY", "ASSIGNMENT GROUP",
		"ASSIGNED TO", "OPENED"}
	if err := rt.Console.Emit(output, headers, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d security incident(s)", len(found))
	if len(found) == limit {
		rt.Console.Note("there may be more: --limit %d stopped the list", limit)
	}
	return nil
}

func sirRaiseCommand(rt *Runtime) *cobra.Command {
	var common Common
	var description string
	var values []string
	var write bool
	command := &cobra.Command{
		Use:   "raise SHORT_DESCRIPTION",
		Short: "Raise a security incident.",
		Long: "Raise a security incident. SHORT_DESCRIPTION is what happened, in a line.\n\n" +
			"--set gives any field snow sir fields lists as settable. A choice is given by its value or its label " +
			"('category=Phishing', 'severity=High'), a reference by its sys_id or the name it is shown by (a group's name; a " +
			"person's name, user ID or email), a list of either with commas between, and a date as YYYY-MM-DD HH:MM:SS in UTC. " +
			"Everything is checked against the instance before anything is sent.\n\n" +
			"Without --write this only says what it would raise, and exits 3. An open security incident with the same short " +
			"description already is left alone, so a second run raises nothing. It is sent once: after a timeout it is not sent " +
			"again, in case it was made. Needs sn_si.analyst (or admin).",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			asked := securityincidents.Asked{ShortDescription: args[0]}
			if cmd.Flags().Changed("description") {
				asked.Values = append(asked.Values, securityincidents.Given{Name: "description", Text: description})
			}
			for _, value := range values {
				given, err := sirGiven(value)
				if err != nil {
					return err
				}
				asked.Values = append(asked.Values, given)
			}
			return raiseSecurityIncident(rt, output, common.Profile, asked, write)
		},
	}
	flags := command.Flags()
	flags.StringVarP(&description, "description", "d", "", "The full description.")
	flags.VarP(namedList{&values, "FIELD=VALUE"}, "set", "s", "Any other field, e.g. 'severity=High' or 'assignment_group=Security'. Repeatable.")
	flags.BoolVar(&write, "write", false, writeHelp)
	snowOutput(command, &common, false)
	return command
}

// sirGiven is FIELD=VALUE as the two.
func sirGiven(text string) (securityincidents.Given, error) {
	name, value, marked := strings.Cut(text, "=")
	name = util.PythonStrip(name)
	if !marked || name == "" {
		return securityincidents.Given{}, Usagef("--set", "give it as FIELD=VALUE, not %s", util.PythonRepr(text))
	}
	return securityincidents.Given{Name: name, Text: value}, nil
}

// raiseSecurityIncident checks everything asked against the instance, says what it would
// raise or raises it, and says where the security incident is.
func raiseSecurityIncident(rt *Runtime, output render.Output, profile string, asked securityincidents.Asked, write bool) error {
	client, selected, err := rt.SnowSecurityIncidents(profile)
	if err != nil {
		return err
	}
	planned, err := securityincidents.Read(rt.Ctx(), client, asked)
	if err != nil {
		return err
	}
	outcome, made, stopped, err := securityincidents.CarryOut(rt.Ctx(), client, planned, write)
	if err != nil {
		return err
	}
	ended := reportChanges(rt, output, []securityincidents.Outcome{outcome}, changeReport[securityincidents.Plan]{
		What: "security incident", Columns: [2]string{"number", "short_description"},
		Named: func(one securityincidents.Plan) (string, string) {
			for _, raised := range []*securityincidents.SecurityIncident{made, one.Existing} {
				if raised != nil {
					return raised.Number, one.ShortDescription
				}
			}
			return "(new)", one.ShortDescription
		},
		Limit: 1, Write: write, Stopped: stopped,
	})
	// Where it is follows the table, whatever the run ends with.
	if made != nil {
		rt.Console.Note("raised %s: %s", made.Number, sirLink(selected, *made))
	} else if planned.Existing != nil {
		rt.Console.Note("%s is open with that short description already: %s", planned.Existing.Number, sirLink(selected, *planned.Existing))
	}
	return ended
}

// sirLink is the security incident's own page on the instance.
func sirLink(profile servicenow.Profile, one securityincidents.SecurityIncident) string {
	return profile.Instance + "/" + securityincidents.Table + ".do?sys_id=" + one.SysID
}
