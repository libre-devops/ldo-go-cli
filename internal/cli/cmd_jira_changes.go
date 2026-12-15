package cli

import (
	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/atlassian/jira"
)

// Commands that change Jira issues: assign, transition, label and comment.
//
// Each reads the issues named, says what it would change about each, and changes nothing
// without --write. What is already as asked is left alone, so a command run twice changes
// nothing the second time. jiraChangeCommands gives them to the reading commands of
// cmd_jira.go.

// jiraKeysHelp is what a command says of its arguments.
const jiraKeysHelp = `KEY: The issues' keys: "OPS-1,OPS-2", several arguments, or - to read stdin.`

// jiraWriteHelp is what every one of them says of --write, but for its last sentences.
const jiraWriteHelp = "Without --write this only says what it would change, and exits 3 when there is something to change. "

// jiraChangeCommands are the commands that change issues.
func jiraChangeCommands(rt *Runtime) []*cobra.Command {
	return []*cobra.Command{jiraAssignCommand(rt), jiraTransitionCommand(rt), jiraLabelCommand(rt), jiraCommentCommand(rt)}
}

// issueChange is what the four commands share: where the issues' keys come from, how the
// result is shown, and --write and --max-changes.
type issueChange struct {
	common Common
	names  NameFlags
	flags  changeFlags
}

// add gives cmd the options the four share.
func (c *issueChange) add(cmd *cobra.Command) {
	c.names.Add(cmd)
	c.flags.add(cmd)
	atlassianOutput(cmd, &c.common, true)
}

// run reads each issue, says what is asked would change about it, and with --write
// changes it. Every issue is read before any is changed, so one that cannot be found, or
// cannot be changed as asked, stops the run with nothing changed. asked gives what the
// command's own options ask for, or the usage error they make.
func (c *issueChange) run(rt *Runtime, args []string, asked func() (jira.Asked, error)) error {
	output, err := c.common.Output(rt)
	if err != nil {
		return err
	}
	if err := c.flags.check(); err != nil {
		return err
	}
	wanted, err := asked()
	if err != nil {
		return err
	}
	keys, err := c.names.Names(rt, args, "issues")
	if err != nil {
		return err
	}
	_, client, err := withJira(rt, c.common.Profile)
	if err != nil {
		return err
	}
	plans, err := jira.Read(rt.Ctx(), client, keys, wanted)
	if err != nil {
		return err
	}
	outcomes, stopped, err := jira.CarryOut(rt.Ctx(), client, plans, c.flags.write, c.flags.limit)
	if err != nil {
		return err
	}
	return reportChanges(rt, output, outcomes, changeReport[jira.Plan]{
		What: "issue", Columns: [2]string{"key", "summary"}, Named: issueNamed,
		Limit: c.flags.limit, Write: c.flags.write, Stopped: stopped,
	})
}

// issueNamed is the two things that say which issue a plan is for.
func issueNamed(planned jira.Plan) (string, string) {
	return planned.Issue.Key, planned.Issue.Summary
}

func jiraAssignCommand(rt *Runtime) *cobra.Command {
	change := &issueChange{}
	var to string
	var me, nobody bool
	command := &cobra.Command{
		Use:   "assign [KEY]...",
		Short: "Give issues to someone: a person by name or email (--to), you (--me), or nobody (--nobody).",
		Long: "Give issues to someone: a person by name or email (--to), you (--me), or nobody (--nobody).\n\n" +
			"The person is looked for among those who can be given issues in each issue's project. More than one match " +
			"is refused, with their names: give more of the name. An email hidden by its owner's privacy settings is not " +
			"found by: use the name.\n\n" +
			jiraWriteHelp + "An issue that person has already is left alone. Jira emails an issue's watchers about each " +
			"change. Needs Assign Issues in the project.\n\n" + jiraKeysHelp,
		RunE: func(cmd *cobra.Command, args []string) error {
			return change.run(rt, args, func() (jira.Asked, error) {
				return assignAsked(to, cmd.Flags().Changed("to"), me, nobody)
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&to, "to", "", "Who gets them: the start of their name, or their email, as Jira shows it.")
	flags.BoolVar(&me, "me", false, "Give them to you.")
	flags.BoolVar(&nobody, "nobody", false, "Take their assignee away.")
	change.add(command)
	return command
}

// assignAsked is who an issue is to go to: the one named, you, or nobody, and only one of
// them. named says whether --to was given at all.
func assignAsked(to string, named, me, nobody bool) (jira.Asked, error) {
	chosen := 0
	for _, given := range []bool{named, me, nobody} {
		if given {
			chosen++
		}
	}
	if chosen != 1 {
		return jira.Asked{}, &UsageError{Message: "give one of --to, --me or --nobody"}
	}
	// A name with nothing in it would be read as nobody: that is --nobody's to ask for.
	if named && jira.Blank(to) {
		return jira.Asked{}, Usagef("--to", "name the person, or use --nobody")
	}
	if me {
		return jira.Asked{Me: true}, nil
	}
	// Nobody is the empty name, which --to is left as when it was not given.
	return jira.Asked{Assignee: &to}, nil
}

func jiraTransitionCommand(rt *Runtime) *cobra.Command {
	change := &issueChange{}
	var to, via string
	command := &cobra.Command{
		Use:   "transition [KEY]...",
		Short: "Move issues to a status, by the transition their workflow has for it.",
		Long: "Move issues to a status, by the transition their workflow has for it.\n\n" +
			"Which statuses an issue can reach depends on its project's workflow and on where it stands. When none of its " +
			"transitions leads to the status, the run is refused, naming those it has; when several do, name the one to " +
			"take with --via. A transition whose screen will not go without a field (a resolution, say) is refused too: " +
			"make that move in Jira.\n\n" +
			jiraWriteHelp + "An issue in that status already is left alone. Jira emails an issue's watchers about each " +
			"change. Needs Transition Issues in the project.\n\n" + jiraKeysHelp,
		RunE: func(cmd *cobra.Command, args []string) error {
			return change.run(rt, args, func() (jira.Asked, error) {
				if !cmd.Flags().Changed("to") {
					return jira.Asked{}, Usagef("--to", "--to is required")
				}
				asked := jira.Asked{Status: &to}
				if cmd.Flags().Changed("via") {
					asked.Via = &via
				}
				return asked, nil
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&to, "to", "", "The status to move them to, by its name.")
	flags.StringVar(&via, "via", "", "The transition to take, by its name, when more than one leads there.")
	change.add(command)
	return command
}

func jiraLabelCommand(rt *Runtime) *cobra.Command {
	change := &issueChange{}
	var add, remove []string
	command := &cobra.Command{
		Use:   "label [KEY]...",
		Short: "Give issues labels, or take labels away.",
		Long: "Give issues labels, or take labels away.\n\n" +
			"A label is one word, matched as it is written, capitals and all. An issue that has a label to add already, or " +
			"has not got one to remove, is left alone. Each label is added or removed on its own, so a label someone else " +
			"adds meanwhile is kept.\n\n" +
			jiraWriteHelp + "Jira emails an issue's watchers about each change. Needs Edit Issues in the project.\n\n" + jiraKeysHelp,
		RunE: func(_ *cobra.Command, args []string) error {
			return change.run(rt, args, func() (jira.Asked, error) {
				return jira.Asked{AddLabels: add, RemoveLabels: remove}, nil
			})
		},
	}
	flags := command.Flags()
	flags.StringArrayVar(&add, "add", nil, "A label to give them. Repeatable.")
	flags.StringArrayVar(&remove, "remove", nil, "A label to take away. Repeatable.")
	change.add(command)
	return command
}

func jiraCommentCommand(rt *Runtime) *cobra.Command {
	change := &issueChange{}
	var message string
	command := &cobra.Command{
		Use:   "comment [KEY]...",
		Short: "Add a comment to issues, as plain text.",
		Long: "Add a comment to issues, as plain text.\n\n" +
			"Each line of the comment is a paragraph: no Markdown is read, and blank lines and the spaces around a line are " +
			"dropped. An issue that has a comment saying exactly this already is left alone, so running the command again " +
			"adds no second one. A comment is sent once: after a timeout it is not sent again, in case it was taken.\n\n" +
			jiraWriteHelp + "Jira emails an issue's watchers about each comment. Needs Add Comments in the project.\n\n" + jiraKeysHelp,
		RunE: func(cmd *cobra.Command, args []string) error {
			return change.run(rt, args, func() (jira.Asked, error) {
				if !cmd.Flags().Changed("message") {
					return jira.Asked{}, Usagef("--message", "--message is required")
				}
				return jira.Asked{Comment: &message}, nil
			})
		},
	}
	command.Flags().StringVarP(&message, "message", "m", "", "The comment.")
	change.add(command)
	return command
}
