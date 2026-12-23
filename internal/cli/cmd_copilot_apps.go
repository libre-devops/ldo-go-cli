package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/copilot"
)

// The organisation's app catalog: list its apps, show one, and publish an app package (a
// Microsoft 365 Copilot agent is one) or a new version of one.
//
// list and show only read. publish checks the package offline first, as copilot validate
// does, reads the catalog, says what it would publish, and sends nothing without --write.
// An app in the catalog already, or a version it has already, is left alone, so a second
// run publishes nothing. Publishing is for a signed-in user only: Graph has no application
// permission for it.

var (
	appHeaders        = []string{"APP", "VERSION", "STATE", "CHANGED", "ID", "MANIFEST ID"}
	appVersionHeaders = []string{"VERSION", "STATE", "CHANGED", "DESCRIPTION", "ID"}
	appStateColours   = map[string]string{copilot.Published: "green", copilot.Submitted: "yellow", copilot.Rejected: "red"}
	// applicationAuth is the sign-ins that are an application's own.
	applicationAuth = []string{"client-secret", "workload-identity", "managed-identity"}
)

const delegatedHint = "Graph publishes an app only for a signed-in user, and has no application permission for it: use a profile " +
	`with auth = "interactive", "device-code" or "azure-cli", signed in as a person`

// failuresNamed is the most failures a refused package names; copilot validate shows them
// all.
const failuresNamed = 3

// copilotApps is copilot apps: list, show and publish.
func copilotApps(rt *Runtime) *cobra.Command {
	group := newGroup("apps", "The organisation's app catalog: list its apps, show one, and publish an app package or a new version of one.")
	group.AddCommand(appsList(rt), appsShow(rt), appsPublish(rt))
	return group
}

func catalogClient(rt *Runtime, profile microsoft.Profile) (*copilot.Client, error) {
	api, err := rt.API(profile)
	if err != nil {
		return nil, err
	}
	return copilot.New(api)
}

func appsList(rt *Runtime) *cobra.Command {
	common := &Common{}
	short := "The organisation's own apps in the catalog: each one's latest version and its state (published, submitted for " +
		"review, or rejected), and its two ids, the catalog's and the one in its manifest."
	command := &cobra.Command{
		Use:   "list",
		Short: short,
		Long: short + "\n\nAn app just published can take a day or two to be listed. Needs AppCatalog.Read.All on the Graph token, " +
			"or AppCatalog.Submit or AppCatalog.ReadWrite.All.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			profile, err := rt.Profile(common.Profile)
			if err != nil {
				return err
			}
			client, err := catalogClient(rt, profile)
			if err != nil {
				return err
			}
			found, err := client.Apps(rt.Ctx())
			if err != nil {
				return err
			}
			rows, records := make([][]render.Cell, len(found)), make([]any, len(found))
			for index, app := range found {
				rows[index], records[index] = appRow(rt, app), appRecord(app)
			}
			if err := rt.Console.Emit(output, appHeaders, rows, records); err != nil {
				return err
			}
			rt.Console.Note("%d app(s) in the catalog (profile %s)", len(found), profile.Name)
			return nil
		},
	}
	common.AddOutput(command, true)
	return command
}

func appsShow(rt *Runtime) *cobra.Command {
	common := &Common{}
	command := &cobra.Command{
		Use:   "show APP_ID",
		Short: "One app in the catalog: its ids, and each of its versions with its state.",
		Long: "One app in the catalog: its ids, and each of its versions with its state.\n\n" +
			"APP_ID: The app's id, as apps list shows it, or the id in its manifest.",
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			profile, err := rt.Profile(common.Profile)
			if err != nil {
				return err
			}
			client, err := catalogClient(rt, profile)
			if err != nil {
				return err
			}
			app, err := client.App(rt.Ctx(), args[0])
			if err != nil {
				return err
			}
			if output != render.Table {
				return rt.Console.Emit(output, appHeaders, [][]render.Cell{appRow(rt, app)}, appRecord(app))
			}
			printApp(rt, app)
			return nil
		},
	}
	common.AddOutput(command, false)
	return command
}

// printApp is the app's facts, then a table of its versions, newest first.
func printApp(rt *Runtime, app copilot.CatalogApp) {
	latest, _ := app.Latest()
	changed := ""
	if !latest.Changed.IsZero() {
		changed = rt.Console.When(latest.Changed)
	}
	rt.Console.Println(pairs(rt, [][2]string{
		{"App", app.Name}, {"ID", app.ID}, {"Manifest ID", app.ExternalID}, {"Distribution", app.DistributionMethod},
		{"Version", latest.Version}, {"State", latest.State}, {"Changed", changed},
	}))
	rt.Console.Println("")
	rt.Console.Println(title(rt, "Versions"))
	rows := [][]render.Cell{}
	for _, version := range slices.Backward(app.Definitions) {
		rows = append(rows, []render.Cell{render.Plain(version.Version), appState(version.State), render.Plain(rt.Console.When(version.Changed)),
			render.Plain(version.ShortDescription), render.Plain(version.ID)})
	}
	rt.Console.Println(rt.Console.Table(appVersionHeaders, rows))
}

func appRow(rt *Runtime, app copilot.CatalogApp) []render.Cell {
	latest, read := app.Latest()
	version := latest.Version
	if !read {
		version = "-"
	}
	return []render.Cell{render.Plain(app.Name), render.Plain(version), appState(latest.State), render.Plain(rt.Console.When(latest.Changed)),
		render.Plain(app.ID), render.Plain(app.ExternalID)}
}

func appState(state string) render.Cell {
	return render.Coloured(or(state, "-"), appStateColours[strings.ToLower(state)])
}

// appRecord is an app as -o json gives it: its ids, its latest version and every version.
func appRecord(app copilot.CatalogApp) map[string]any {
	versions := []any{}
	for _, version := range app.Definitions {
		versions = append(versions, map[string]any{"id": version.ID, "version": version.Version, "state": orNil(version.State),
			"short_description": orNil(version.ShortDescription), "changed": render.ISO(version.Changed)})
	}
	record := map[string]any{"name": app.Name, "id": app.ID, "manifest_id": app.ExternalID,
		"distribution_method": orNil(strings.ToLower(app.DistributionMethod)), "version": nil, "state": nil, "versions": versions}
	if latest, read := app.Latest(); read {
		record["version"], record["state"] = latest.Version, latest.State
	}
	return record
}

func appsPublish(rt *Runtime) *cobra.Command {
	common := &Common{}
	change := &changeFlags{}
	var update string
	var review bool
	short := "Publish an app package to the organisation's catalog, or with --update a new version of an app in it. --review " +
		"submits it for an administrator to review instead."
	command := &cobra.Command{
		Use:   "publish ZIP",
		Short: short,
		Long: short + "\n\n" +
			"The package is checked offline first, as copilot validate checks it, and one that fails is refused with nothing " +
			"sent. The catalog is read next: a package whose manifest id is there already is left alone (a new version goes with " +
			"--update), and so is a version the app has already, so a second run publishes nothing. A version older than the " +
			"app's latest, or one starting with 0, is refused. An app just published can take a day or two to be listed.\n\n" +
			"Without --write this only says what it would publish, and exits 3. A package submitted for review waits for an " +
			"administrator, and the run exits 3. Graph publishes only for a signed-in user, so a profile that signs in as an " +
			"application is refused. Publishing needs AppCatalog.ReadWrite.All on the Graph token (AppCatalog.Submit is enough " +
			"for --review), and a new version also needs the Teams Service Administrator role or higher.\n\n" +
			"ZIP: The app package: a zip with manifest.json at its root.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := change.check(); err != nil {
				return err
			}
			if err := existingFile("ZIP", args[0]); err != nil {
				return err
			}
			profile, err := rt.Profile(common.Profile)
			if err != nil {
				return err
			}
			var updated *string
			if cmd.Flags().Changed("update") {
				updated = &update
			}
			client, planned, err := publishPlan(rt, profile, args[0], updated, review)
			if err != nil {
				return err
			}
			outcomes, stopped, err := copilot.CarryOut(rt.Ctx(), client, []copilot.Plan{planned}, change.write, change.limit)
			if err != nil {
				return err
			}
			return reportChanges(rt, output, outcomes, changeReport[copilot.Plan]{
				What: "app", Columns: [2]string{"app", "package"},
				Named: func(planned copilot.Plan) (string, string) {
					return planned.Package.Name, pathlib.Name(planned.Package.Path)
				},
				Limit: change.limit, Write: change.write, Stopped: stopped, Waiting: copilot.SubmittedForReview,
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&update, "update", "", "Publish the package as a new version of this app, by its id as apps list shows it or the id "+
		"in its manifest.")
	flags.BoolVar(&review, "review", false, "Submit the package for an administrator to review, rather than publish it: all "+
		"AppCatalog.Submit allows.")
	change.add(command)
	common.AddOutput(command, true)
	return command
}

// existingFile is a usage error for an argument naming a file that is not there, or is a
// folder, or cannot be read.
func existingFile(name, path string) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return Usagef(name, "file %s does not exist.", util.PythonRepr(path))
	}
	return pathOption(name, "file", path)
}

// publishPlan is the catalog, and what publishing the package at path would change in it
// as it stands: a new app, or with update a new version of that one. A profile that signs in
// as an application, and a package that fails the offline check, are refused before the
// catalog is read.
func publishPlan(rt *Runtime, profile microsoft.Profile, path string, update *string, review bool) (*copilot.Client, copilot.Plan, error) {
	refused := func(err error) (*copilot.Client, copilot.Plan, error) { return nil, copilot.Plan{}, err }
	if slices.Contains(applicationAuth, profile.Auth) {
		return refused(errs.Configf("profile %s signs in as an application (auth = %s)", util.PythonRepr(profile.Name),
			util.PythonRepr(profile.Auth)).WithHint(delegatedHint))
	}
	given, err := copilot.ReadPackage(path)
	if err != nil {
		return refused(err)
	}
	if err := refuseFailures(given); err != nil {
		return refused(err)
	}
	if err := refuseApplicationToken(rt, profile); err != nil {
		return refused(err)
	}
	client, err := catalogClient(rt, profile)
	if err != nil {
		return refused(err)
	}
	if update == nil {
		found, err := client.ByExternalID(rt.Ctx(), given.AppID)
		if err != nil {
			return refused(err)
		}
		return client, copilot.PlanNew(given, found, review), nil
	}
	app, err := client.App(rt.Ctx(), *update)
	if err != nil {
		return refused(err)
	}
	return client, copilot.PlanUpdate(given, app, review), nil
}

// refuseApplicationToken is a Config error for a profile whose Graph token is an
// application's: an Azure CLI signed in as a service principal, say.
func refuseApplicationToken(rt *Runtime, profile microsoft.Profile) error {
	api, err := rt.API(profile)
	if err != nil {
		return err
	}
	token, err := api.Bearer(api.Cloud.GraphURL).Token(rt.Ctx())
	if err != nil {
		return err
	}
	decoded, err := microsoft.DecodeToken(token)
	if err != nil {
		return err
	}
	if decoded.IdentityType() == "app" {
		return errs.Configf("profile %s signs in as an application", util.PythonRepr(profile.Name)).WithHint(delegatedHint)
	}
	return nil
}

// refuseFailures is an Input error naming the first few things the offline check fails a
// package on.
func refuseFailures(given copilot.Package) error {
	failures := []string{}
	for _, finding := range given.Findings() {
		if finding.Level == copilot.Fail {
			failures = append(failures, strings.TrimSpace(finding.File+" "+finding.Path)+": "+finding.Message)
		}
	}
	if len(failures) == 0 {
		return nil
	}
	named, more := failures, ""
	if len(failures) > failuresNamed {
		named, more = failures[:failuresNamed], fmt.Sprintf("; and %d more", len(failures)-failuresNamed)
	}
	return errs.Inputf("%s fails %d check(s): %s%s", given.Path, len(failures), strings.Join(named, "; "), more).
		WithHint("see them all with %s", brand.Suggest("copilot validate "+given.Path))
}
