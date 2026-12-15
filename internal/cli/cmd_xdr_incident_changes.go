package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/incidents"
)

// Commands that change incidents: assign, status, classify, close, comment and tag.
//
// Each reads the incidents named, says what it would change about each, and changes
// nothing without --write. What is already as asked is left alone, so a command run twice
// changes nothing the second time. incidentChangeCommands adds them to the reading
// commands of cmd_xdr_incidents.go.

// What each command's help ends with: what it does without --write, and its arguments.
const (
	incidentDryRunHelp = "Without --write this only says what it would change, and exits 3 when there is something to change."
	incidentIDsHelp    = `ID: The incidents' numbers: "1,2,3", several arguments, or - to read stdin.`
)

// incidentChangeCommands are the commands that change incidents, in the order --help
// lists them.
func incidentChangeCommands(rt *Runtime) []*cobra.Command {
	return []*cobra.Command{incidentAssign(rt), incidentStatus(rt), incidentClassify(rt), incidentClose(rt),
		incidentComment(rt), incidentTag(rt)}
}

// incidentChange is what every command that changes incidents takes: the incidents named,
// --write and --max-changes, and how to show what became of them.
type incidentChange struct {
	common  Common
	names   NameFlags
	changes changeFlags
}

// add gives cmd the options they share.
func (c *incidentChange) add(cmd *cobra.Command) {
	c.names.Add(cmd)
	c.changes.add(cmd)
	c.common.AddOutput(cmd, true)
}

// start is the output asked for, once the options every one of them takes can be used.
func (c *incidentChange) start(rt *Runtime) (render.Output, error) {
	output, err := c.common.Output(rt)
	if err != nil {
		return "", err
	}
	return output, c.changes.check()
}

// run reads each incident named, says what asked would change about it, and with --write
// changes it. Every incident is read before any is changed, so one that cannot be found
// stops the run with nothing changed. With me, the owner asked for is whoever is signed in.
func (c *incidentChange) run(rt *Runtime, output render.Output, args []string, asked incidents.Asked, me bool) error {
	ids, err := c.names.Names(rt, args, "incidents")
	if err != nil {
		return err
	}
	client, err := incidentsClient(rt, c.common.Profile)
	if err != nil {
		return err
	}
	if me {
		name, err := client.SignedInUser(rt.Ctx())
		if err != nil {
			return err
		}
		asked.AssignedTo = &name
	}
	wanted, err := incidents.Check(asked)
	if err != nil {
		return err
	}
	var found []incidents.Incident
	seen := map[string]bool{}
	for _, id := range ids {
		incident, err := client.Incident(rt.Ctx(), id, false)
		if err != nil {
			return err
		}
		// By the id Graph gives it: an incident named twice (7 and 007) is changed once.
		if !seen[incident.ID] {
			seen[incident.ID] = true
			found = append(found, incident)
		}
	}
	plans := make([]incidents.Plan, len(found))
	for index, incident := range found {
		if plans[index], err = incidents.PlanFor(incident, wanted); err != nil {
			return err
		}
	}
	outcomes, stopped, err := incidents.CarryOut(rt.Ctx(), client, plans, c.changes.write, c.changes.limit)
	if err != nil {
		return err
	}
	return reportChanges(rt, output, outcomes, changeReport[incidents.Plan]{
		What: "incident", Columns: [2]string{"id", "title"}, Named: incidentNamed,
		Limit: c.changes.limit, Write: c.changes.write, Stopped: stopped,
	})
}

// incidentNamed is the two things that say which incident a plan is for.
func incidentNamed(planned incidents.Plan) (string, string) {
	return planned.Incident.ID, planned.Incident.Title
}

// incidentHelp is a command's help: what it does, then more about it, a paragraph each,
// and last what its arguments are.
func incidentHelp(short string, paragraphs ...string) string {
	return strings.Join(append(append([]string{short}, paragraphs...), incidentIDsHelp), "\n\n")
}

// given is a text option's value when it was given, and nil when it was not: an option
// given as nothing is not one left out.
func given(cmd *cobra.Command, name, value string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &value
}

// needed is a usage error for an option that has to be given, and was not.
func needed(cmd *cobra.Command, name string) error {
	if cmd.Flags().Changed(name) {
		return nil
	}
	return Usagef("--"+name, "--%s is required", name)
}

func incidentAssign(rt *Runtime) *cobra.Command {
	shared := &incidentChange{}
	var to string
	var me, nobody bool
	short := "Give incidents an owner: someone by name (--to), you (--me), or nobody (--nobody)."
	command := &cobra.Command{
		Use:   "assign [ID]...",
		Short: short,
		Long: incidentHelp(short, incidentDryRunHelp+" An incident that has that owner already is left alone. "+
			"Needs SecurityIncident.ReadWrite.All and a role such as Security Operator: use a profile with your own app registration."),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := shared.start(rt)
			if err != nil {
				return err
			}
			owner := given(cmd, "to", to)
			chosen := 0
			for _, one := range []bool{owner != nil, me, nobody} {
				if one {
					chosen++
				}
			}
			if chosen != 1 {
				return Usagef("", "give one of --to, --me or --nobody")
			}
			if owner != nil && incidents.Blank(*owner) {
				return Usagef("--to", "name the owner, or use --nobody")
			}
			// --me is filled in once there is a client to ask who that is.
			return shared.run(rt, output, args, incidents.Asked{AssignedTo: &to}, me)
		},
	}
	flags := command.Flags()
	flags.StringVar(&to, "to", "", "The owner, by user principal name.")
	flags.BoolVar(&me, "me", false, "Assign them to you.")
	flags.BoolVar(&nobody, "nobody", false, "Take their owner away.")
	shared.add(command)
	return command
}

func incidentStatus(rt *Runtime) *cobra.Command {
	shared := &incidentChange{}
	var to string
	short := "Say where incidents stand: active, or in progress. Reopens one that was resolved."
	command := &cobra.Command{
		Use:   "status [ID]...",
		Short: short,
		Long: incidentHelp(short, incidentDryRunHelp+" To resolve incidents use close, which records what they were. "+
			"Needs what assign does."),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := shared.start(rt)
			if err != nil {
				return err
			}
			if err := needed(cmd, "to"); err != nil {
				return err
			}
			wanted, err := incidents.StatusNamed(to)
			if err != nil {
				return err
			}
			if wanted == incidents.Resolved {
				return Usagef("--to", "use close to resolve incidents: it records what they were")
			}
			return shared.run(rt, output, args, incidents.Asked{Status: &wanted}, false)
		},
	}
	command.Flags().StringVar(&to, "to", "", "active or in-progress.")
	shared.add(command)
	return command
}

// classification is --as and --determination, which classify and close both take.
type classification struct {
	as            string
	determination string
}

func (c *classification) add(cmd *cobra.Command) {
	flags := cmd.Flags()
	names := make([]string, len(incidents.Classifications))
	for index, one := range incidents.Classifications {
		names[index] = one.Typed
	}
	flags.StringVar(&c.as, "as", "", "What the incidents were: "+strings.Join(names, ", ")+".")
	flags.StringVar(&c.determination, "determination", "", "What sort of thing they were: one of the classification's own, named above.")
}

// read is Graph's classification and determination for the two given.
func (c *classification) read(cmd *cobra.Command) (string, string, error) {
	if err := needed(cmd, "as"); err != nil {
		return "", "", err
	}
	return incidents.Classified(c.as, given(cmd, "determination", c.determination))
}

func incidentClassify(rt *Runtime) *cobra.Command {
	shared := &incidentChange{}
	what := &classification{}
	short := "Say what incidents were: a classification, and its determination."
	command := &cobra.Command{
		Use:   "classify [ID]...",
		Short: short,
		Long: incidentHelp(short, "The two go together, as the Defender portal offers them. true-positive takes "+
			"multi-staged-attack, malicious-user-activity, compromised-account, malware, phishing, unwanted-software or other. "+
			"informational (expected activity) takes security-testing, line-of-business-application, confirmed-activity or "+
			"other. false-positive takes not-malicious, not-enough-data-to-validate or other. not-set takes a classification "+
			"away, and takes no determination.", incidentDryRunHelp+" Needs what assign does."),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := shared.start(rt)
			if err != nil {
				return err
			}
			found, sortOf, err := what.read(cmd)
			if err != nil {
				return err
			}
			return shared.run(rt, output, args, incidents.Asked{Classification: &found, Determination: &sortOf}, false)
		},
	}
	what.add(command)
	shared.add(command)
	return command
}

func incidentClose(rt *Runtime) *cobra.Command {
	shared := &incidentChange{}
	what := &classification{}
	var comment string
	short := "Resolve incidents, recording what they were: a classification and its determination."
	command := &cobra.Command{
		Use:   "close [ID]...",
		Short: short,
		Long: incidentHelp(short, "The classifications and their determinations are those of classify, and one is always "+
			"given: not-set does not close an incident. --comment is the reason, which the portal shows beside the resolution. "+
			"An incident already resolved as asked is left alone; the status command reopens one.",
			incidentDryRunHelp+" Needs what assign does."),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := shared.start(rt)
			if err != nil {
				return err
			}
			found, sortOf, err := what.read(cmd)
			if err != nil {
				return err
			}
			if found == incidents.NotSet {
				return Usagef("--as", "closing an incident records what it was: give a classification")
			}
			resolved := incidents.Resolved
			return shared.run(rt, output, args, incidents.Asked{Status: &resolved, Classification: &found, Determination: &sortOf,
				ResolvingComment: given(cmd, "comment", comment)}, false)
		},
	}
	what.add(command)
	command.Flags().StringVar(&comment, "comment", "", "Why they are resolved: the note the portal shows beside the resolution.")
	shared.add(command)
	return command
}

func incidentComment(rt *Runtime) *cobra.Command {
	shared := &incidentChange{}
	var message string
	short := "Add a comment to incidents."
	command := &cobra.Command{
		Use:   "comment [ID]...",
		Short: short,
		Long: incidentHelp(short, "A comment cannot be taken back once it is made. An incident that has a comment saying "+
			"exactly this already is left alone, so running the command again adds no second one.",
			incidentDryRunHelp+" Needs what assign does."),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := shared.start(rt)
			if err != nil {
				return err
			}
			if err := needed(cmd, "message"); err != nil {
				return err
			}
			return shared.run(rt, output, args, incidents.Asked{Comment: &message}, false)
		},
	}
	command.Flags().StringVarP(&message, "message", "m", "", "The comment.")
	shared.add(command)
	return command
}

func incidentTag(rt *Runtime) *cobra.Command {
	shared := &incidentChange{}
	var add, remove []string
	short := "Give incidents tags, or take tags away: the tags people give, not Defender's own."
	command := &cobra.Command{
		Use:   "tag [ID]...",
		Short: short,
		Long: incidentHelp(short, "A tag is matched as it is written, capitals and all. An incident that has a tag to add "+
			"already, or has not got one to remove, is left alone. Graph takes an incident's tags as a whole list, so a tag "+
			"someone else adds between this reading them and writing them is lost.",
			incidentDryRunHelp+" Needs what assign does."),
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := shared.start(rt)
			if err != nil {
				return err
			}
			return shared.run(rt, output, args, incidents.Asked{AddTags: add, RemoveTags: remove}, false)
		},
	}
	flags := command.Flags()
	flags.StringArrayVar(&add, "add", nil, "A tag to give them. Repeatable.")
	flags.StringArrayVar(&remove, "remove", nil, "A tag to take away. Repeatable.")
	shared.add(command)
	return command
}
