package cli

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/pim"
)

// The pim commands that change which of your roles are active: activate and deactivate.
//
// Each reads how the roles named stand for whoever is signed in, says what it would ask
// for, and sends nothing without --write. A role that is as asked already is left alone,
// so a command run twice sends nothing the second time. Only your own roles: nothing here
// assigns a role to anyone, or approves a request. They join the reading commands in
// pimCommand (cmd_pim.go), and use what those share.

const pimRolesHelp = `ROLE is a role, by name, each its own argument: "Global Reader" Owner. A name with a space in it is quoted.`

// pimNamed is which roles a command was given, and where: role names, with a scope for
// Azure roles, or groups. A scope that was not given is nil, which is not one given empty.
type pimNamed struct {
	roles          []string
	scope          *string
	directoryScope *string
	groups         []string
	owner          bool
}

// pimNamedFlags are the options that say which roles, and where.
type pimNamedFlags struct {
	scope, directoryScope string
	groups                []string
	owner                 bool
}

func (f *pimNamedFlags) add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&f.scope, "scope", "", "For Azure roles: where the roles are yours, e.g. /subscriptions/SUBSCRIPTION_ID.")
	flags.StringVar(&f.directoryScope, "directory-scope", "",
		"For an Entra role that is yours at more than one directory scope: which, e.g. / or /administrativeUnits/ID.")
	flags.StringArrayVar(&f.groups, "group", nil, "A PIM for Groups group, by name or object id, in place of roles. Repeatable.")
	flags.BoolVar(&f.owner, "owner", false, "With --group: ownership, rather than membership.")
}

// named is what cmd was given: its arguments are the roles.
func (f *pimNamedFlags) named(cmd *cobra.Command, roles []string) pimNamed {
	found := pimNamed{roles: roles, groups: f.groups, owner: f.owner}
	if cmd.Flags().Changed("scope") {
		found.scope = &f.scope
	}
	if cmd.Flags().Changed("directory-scope") {
		found.directoryScope = &f.directoryScope
	}
	return found
}

// area is which of the three PIM areas the roles named are in, once they are named in a
// way that says: groups with --group, Azure roles with --scope, else Entra roles.
func (n pimNamed) area() (string, error) {
	for _, names := range [][]string{n.roles, n.groups} {
		for _, name := range names {
			if pimBlank(name) {
				return "", pimUsage("a role or a group is named by something")
			}
		}
	}
	if len(n.groups) > 0 {
		if len(n.roles) > 0 || n.scope != nil || n.directoryScope != nil {
			return "", pimUsage("give roles, or groups with --group, not both: --scope and --directory-scope are for roles")
		}
		return "groups", nil
	}
	if n.owner {
		return "", pimUsage("--owner goes with --group")
	}
	if len(n.roles) == 0 {
		return "", pimUsage("name a role, or a group with --group")
	}
	if n.scope != nil && n.directoryScope != nil {
		return "", pimUsage("a role is an Azure role (--scope) or an Entra role (--directory-scope), not both")
	}
	if n.scope != nil {
		return "azure", nil
	}
	return "entra", nil
}

// pimUsage is a usage error about how the roles were named, which is no one option's.
func pimUsage(text string) error {
	return &UsageError{Message: "invalid value: " + text}
}

// pimBlank reports whether a name is nothing but space, as the Python ldo counts space:
// the four separators below a space are space too.
func pimBlank(name string) bool {
	return strings.TrimFunc(name, func(char rune) bool {
		return unicode.IsSpace(char) || (char >= 0x1c && char <= 0x1f)
	}) == ""
}

func pimActivate(rt *Runtime) *cobra.Command {
	common := &Common{}
	named := &pimNamedFlags{}
	change := &changeFlags{}
	var reason, span, ticket, ticketSystem string
	short := "Activate roles of your own through PIM: Entra roles by name, Azure roles with --scope, or groups with --group."
	command := &cobra.Command{
		Use:   "activate [ROLE]...",
		Short: short,
		Long: short + "\n\n" + pimRolesHelp + "\n\n" +
			"Only your own, and only those you are eligible for, as the eligible command lists them. How each stands and " +
			"what its settings ask is read before anything is sent. A role active already is left alone, and so is one " +
			"whose request is waiting for approval, or an Azure role deactivated in the last few minutes, which Azure " +
			"refuses to activate. A duration longer than the role allows, or no ticket for a role that wants one, stops " +
			"the run with nothing sent. Without --for a role is active for the longest its settings allow.\n\n" +
			"A role that needs approval is asked for and then waits: the run says so and exits 3, and a later run finds it " +
			"active. Microsoft checks MFA and any Conditional Access authentication context itself: a request it refuses for " +
			"want of one is explained, not answered.\n\n" +
			"Without --write this only says what it would ask for, and exits 3 when there is something to activate. Entra " +
			"roles and groups need a profile that signs in as you with the PIM scopes, which the Azure CLI's token never has; " +
			"Azure roles work with the Azure CLI's sign-in.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := change.check(); err != nil {
				return err
			}
			if !cmd.Flags().Changed("reason") {
				return Usagef("--reason", "--reason is required")
			}
			asked := pim.Asked{Reason: reason, Ticket: ticket, TicketSystem: ticketSystem}
			if cmd.Flags().Changed("for") {
				length, err := pim.Duration(span)
				if err != nil {
					return err
				}
				asked.Duration = &length
			}
			return pimChange(rt, common, change, output, asked, named.named(cmd, args))
		},
	}
	flags := command.Flags()
	flags.StringVarP(&reason, "reason", "r", "", "Why: the justification PIM records.")
	named.add(command)
	flags.StringVar(&span, "for", "", "How long, e.g. 8h, 30m or 1h30m. Default: the longest the role allows.")
	flags.StringVar(&ticket, "ticket", "", "The ticket's number, for a role that wants one.")
	flags.StringVar(&ticketSystem, "ticket-system", "", "With --ticket: the system it is in.")
	change.add(command)
	common.AddOutput(command, true)
	return command
}

func pimDeactivate(rt *Runtime) *cobra.Command {
	common := &Common{}
	named := &pimNamedFlags{}
	change := &changeFlags{}
	short := "Deactivate roles you activated through PIM, before their time is up: Entra roles by name, Azure roles " +
		"with --scope, or groups with --group."
	command := &cobra.Command{
		Use:   "deactivate [ROLE]...",
		Short: short,
		Long: short + "\n\n" + pimRolesHelp + "\n\n" +
			"Only what was activated. A role assigned outright is left alone, with a warning, and so is one activated less " +
			"than five minutes ago, which Microsoft refuses to deactivate. A role that is not active is as asked already.\n\n" +
			"Without --write this only says what it would do, and exits 3 when there is something to deactivate.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := change.check(); err != nil {
				return err
			}
			return pimChange(rt, common, change, output, pim.Asked{Deactivate: true}, named.named(cmd, args))
		},
	}
	named.add(command)
	change.add(command)
	common.AddOutput(command, true)
	return command
}

// pimChange reads how each role stands, says what asked would do about it, and with
// --write sends the requests. Every role is read, and every request planned, before any
// is sent, so a role that is not the person's, or cannot be activated as asked, stops the
// run with nothing sent.
func pimChange(rt *Runtime, common *Common, change *changeFlags, output render.Output, asked pim.Asked, named pimNamed) error {
	area, err := named.area()
	if err != nil {
		return err
	}
	profile, err := rt.Profile(common.Profile)
	if err != nil {
		return err
	}
	client, plans, err := pimPlans(rt, profile, area, named, asked)
	if err != nil {
		return pimHinted(area, err)
	}
	for _, planned := range plans {
		for _, note := range planned.Notes {
			rt.Console.Note("%s", note)
		}
	}
	outcomes, stopped, err := pim.CarryOut(rt.Ctx(), client, plans, change.write, change.limit)
	if err != nil {
		return err
	}
	if stopped != nil {
		stopped = errs.As(pimHinted(area, stopped))
	}
	return reportChanges(rt, output, outcomes, changeReport[pim.Plan]{
		What: "role", Columns: [2]string{"role", "scope"},
		Named:   func(planned pim.Plan) (string, string) { return planned.Standing.Role, planned.Standing.Scope },
		Limit:   change.limit,
		Write:   change.write,
		Stopped: stopped,
		Waiting: pim.Waiting,
		Shown:   map[string]func(any) string{"duration": func(value any) string { return pimDuration(fmt.Sprint(value)) }},
		Called:  func(planned pim.Plan) string { return planned.Standing.Name() },
	})
}

// pimPlans is the area's client, and what asked would change about each role named, as it
// stands for whoever is signed in: the one person the requests are for.
func pimPlans(rt *Runtime, profile microsoft.Profile, area string, named pimNamed, asked pim.Asked) (pim.Changer, []pim.Plan, error) {
	api, err := rt.API(profile)
	if err != nil {
		return nil, nil, err
	}
	me, err := pimSignedIn(rt, api, area)
	if err != nil {
		return nil, nil, err
	}
	client, standings, err := pimStandings(rt, api, area, named, !asked.Deactivate)
	if err != nil {
		return nil, nil, err
	}
	plans := make([]pim.Plan, 0, len(standings))
	for _, standing := range standings {
		planned, err := pim.PlanChange(standing, asked, me, rt.Clock())
		if err != nil {
			return nil, nil, err
		}
		plans = append(plans, planned)
	}
	return client, plans, nil
}

// pimSignedIn is the object id of whoever the profile signs in as, from the token the
// area's API is sent: the one person whose roles these commands change.
func pimSignedIn(rt *Runtime, api microsoft.API, area string) (string, error) {
	resource := api.Cloud.GraphURL
	if area == "azure" {
		resource = api.Cloud.ARMAudience()
	}
	token, err := api.Bearer(resource).Token(rt.Ctx())
	if err != nil {
		return "", err
	}
	decoded, err := microsoft.DecodeToken(token)
	if err != nil {
		return "", err
	}
	return pim.Principal(decoded)
}

// pimStandings is the area's client, and how each role named stands for whoever is signed
// in.
func pimStandings(rt *Runtime, api microsoft.API, area string, named pimNamed, activating bool) (pim.Changer, []pim.Standing, error) {
	if area == "azure" {
		azure, err := pim.NewAzure(api)
		if err != nil {
			return nil, nil, err
		}
		standings, err := azure.Standings(rt.Ctx(), named.roles, *named.scope, activating)
		return azure, standings, err
	}
	graph, err := pim.NewGraph(api)
	if err != nil {
		return nil, nil, err
	}
	if area == "groups" {
		access := "member"
		if named.owner {
			access = "owner"
		}
		standings, err := graph.GroupStandings(rt.Ctx(), named.groups, access, activating)
		return graph, standings, err
	}
	standings, err := graph.RoleStandings(rt.Ctx(), named.roles, named.directoryScope, activating)
	return graph, standings, err
}

// pimHinted is err with what to do about it in this area, when it says: the same error,
// of the same kind. Any other error is as it was.
func pimHinted(area string, err error) error {
	problem := errs.As(err)
	if problem == nil {
		return err
	}
	copied := *problem
	// Why the role itself was refused says more than what a 403 most often means.
	copied.Hint = or(pim.RefusalHint(problem), or(pimHint(area, problem.Error()), problem.Hint))
	return &copied
}
