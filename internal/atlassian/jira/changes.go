package jira

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/atlassian"
	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Changing an issue: who has it, where it stands, its labels and its comments.
//
// PlanFor compares what is asked with the issue as it stands and gives only the
// difference: the changes a person is shown and, for each, what Jira is sent to make it.
// So asking twice changes nothing the second time, and a dry run shows what a real one
// would send. Read plans for several issues, reading each and then only what the request
// needs of it: the people it can be given to, the moves it can make, the comments it has.
// CarryOut then makes each plan's changes through a client, or only says what it would
// do, by the rules everything that changes a site shares (core/changes).
//
// A status is reached by a transition, and which there are depends on the project's
// workflow and on where the issue stands. A transition whose screen will not go without a
// field is left to Jira, where the screen asks for it.

// labelLength is the longest label Jira takes, in characters.
const labelLength = 255

// peopleNamed is how many people a hint names before it stops.
const peopleNamed = 10

var (
	control = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	// unprinted is the control characters a line of a comment cannot hold: all but a tab.
	unprinted = regexp.MustCompile(`[\x00-\x08\x0a-\x1f\x7f]`)
)

// Asked is what to make of an issue. Each part is nil, false or empty when it is to be
// left alone. Assignee is the start of a name or an email to find the person by, or ""
// for nobody; Me gives the issue to whoever the token is for. Via names the transition to
// take to Status when more than one leads there.
type Asked struct {
	Assignee     *string
	Me           bool
	Status       *string
	Via          *string
	AddLabels    []string
	RemoveLabels []string
	Comment      *string
}

// nothing reports whether no part of asked is to be changed.
func (a Asked) nothing() bool {
	return a.Assignee == nil && !a.Me && a.Status == nil && a.Via == nil &&
		len(a.AddLabels) == 0 && len(a.RemoveLabels) == 0 && a.Comment == nil
}

// Step is one request that makes a change: the change it makes (assignee, labels, status
// or comment) and the body Jira is sent for it.
type Step struct {
	Field string
	Body  httpx.Object
}

// Plan is what would change about one issue: the changes (assignee, labels, status or
// comment) and the step that makes each, in the order they are sent. Its Problem is for
// the rules shared with other plans: nothing gives an issue one.
type Plan struct {
	changes.Plan
	Issue Issue
	Steps []Step
}

// add takes one change, and the step that makes it, into the plan; nil is none.
func (p *Plan) add(one *made) {
	if one != nil {
		p.Changes = append(p.Changes, one.change)
		p.Steps = append(p.Steps, one.step)
	}
}

// made is one change, and the step that makes it.
type made struct {
	change changes.Change
	step   Step
}

// Outcome is a plan, and what became of it: to change, changed, as asked already, failed
// or not attempted.
type Outcome = changes.Outcome[Plan]

// Known is what was read to plan a change with: Assignee is the person asked for, once
// found; Transitions the moves the issue can make now; Comments the text of those it has.
// Each is needed only when what is asked calls for it.
type Known struct {
	Assignee    *Person
	Transitions []Transition
	Comments    []string
}

// Source is what Read needs of a client: an issue, and what planning a change to it
// takes.
type Source interface {
	// IssueAsItStands is one issue, by its key.
	IssueAsItStands(ctx context.Context, key string) (Issue, error)
	// Me is whoever the token is for.
	Me(ctx context.Context) (Person, error)
	// Assignable are the people query finds who can be given a project's issues.
	Assignable(ctx context.Context, project, query string) ([]Person, error)
	// Transitions are the moves an issue can make from where it stands.
	Transitions(ctx context.Context, key string) ([]Transition, error)
	// Comments are the text of every comment on an issue.
	Comments(ctx context.Context, key string) ([]string, error)
}

// Changer is what CarryOut needs of a client: a way to make one plan's changes.
type Changer interface {
	// Change makes the changes planned holds.
	Change(ctx context.Context, planned Plan) error
}

// Check is asked with its text trimmed, once it is something Jira would take. An Input
// error for nothing asked, a value that is not one, or parts that do not go together.
func Check(asked Asked) (Asked, error) {
	switch {
	case asked.nothing():
		return Asked{}, errs.Inputf("nothing to change")
	case asked.Me && asked.Assignee != nil:
		return Asked{}, errs.Inputf("an issue goes to one person: you, or the one named")
	case asked.Via != nil && asked.Status == nil:
		return Asked{}, errs.Inputf("a transition is named only with the status it leads to")
	}
	cleaned := Asked{Me: asked.Me}
	var err error
	if cleaned.Assignee, err = lineOf(asked.Assignee, "an assignee"); err != nil {
		return Asked{}, err
	}
	if cleaned.Status, err = nameOf(asked.Status, "a status"); err != nil {
		return Asked{}, err
	}
	if cleaned.Via, err = nameOf(asked.Via, "a transition"); err != nil {
		return Asked{}, err
	}
	if cleaned.AddLabels, err = labelsOf(asked.AddLabels); err != nil {
		return Asked{}, err
	}
	if cleaned.RemoveLabels, err = labelsOf(asked.RemoveLabels); err != nil {
		return Asked{}, err
	}
	if cleaned.Comment, err = commentOf(asked.Comment); err != nil {
		return Asked{}, err
	}
	var both []string
	for _, label := range cleaned.AddLabels {
		if slices.Contains(cleaned.RemoveLabels, label) {
			both = append(both, label)
		}
	}
	if len(both) > 0 {
		return Asked{}, errs.Inputf("a label cannot be both added and removed: %s", strings.Join(both, ", "))
	}
	return cleaned, nil
}

// PlanFor is what asked (checked first) would change about issue as it stands, given what
// is known of it.
//
// An Input error when no transition leads to the status asked for, or the one that does
// will not go without a field; an Ambiguous one when several lead there.
func PlanFor(issue Issue, asked Asked, known Known) (Plan, error) {
	wanted, err := Check(asked)
	if err != nil {
		return Plan{}, err
	}
	planned := Plan{Issue: issue}
	given, err := assigned(issue, wanted, known.Assignee)
	if err != nil {
		return Plan{}, err
	}
	planned.add(given)
	planned.add(labelled(issue, wanted))
	move, err := moved(issue, wanted, known.Transitions)
	if err != nil {
		return Plan{}, err
	}
	planned.add(move)
	said, err := commented(wanted, known.Comments)
	if err != nil {
		return Plan{}, err
	}
	planned.add(said)
	return planned, nil
}

// Read is what asked would change about each issue of keys, read as they stand, in the
// order given. An issue named twice, or by a key it had before it moved to another
// project, is planned once. Nothing is changed: an issue that cannot be read, or cannot
// be changed as asked, is an error here, before anything is.
func Read(ctx context.Context, source Source, keys []string, asked Asked) ([]Plan, error) {
	wanted, err := Check(asked)
	if err != nil {
		return nil, err
	}
	var me *Person
	if wanted.Me {
		found, err := source.Me(ctx)
		if err != nil {
			return nil, err
		}
		me = &found
	}
	people := map[string]Person{}
	planned := map[string]bool{}
	plans := []Plan{}
	for _, key := range keys {
		issue, err := source.IssueAsItStands(ctx, key)
		if err != nil {
			return nil, err
		}
		if planned[issue.Key] {
			continue
		}
		known, err := readFor(ctx, source, issue, wanted, me, people)
		if err != nil {
			return nil, err
		}
		one, err := PlanFor(issue, wanted, known)
		if err != nil {
			return nil, err
		}
		planned[issue.Key] = true
		plans = append(plans, one)
	}
	return plans, nil
}

// CarryOut is what became of each of plans, in order, and the error that stopped the
// changes if one did. Nothing is changed unless write, and nothing at all when more
// issues would change than limit (changes.MaxChanges unless told). After a failure the
// rest are not attempted.
func CarryOut(ctx context.Context, client Changer, plans []Plan, write bool, limit int) ([]Outcome, *errs.Error, error) {
	change := func(planned Plan) error { return client.Change(ctx, planned) }
	return changes.CarryOut(plans, change, write, "issues", limit)
}

// Chosen is the one person text means among those a search found in project: whoever has
// exactly that name or email, else the only one found. A NotFound error for nobody, an
// Ambiguous one when it could be several.
func Chosen(found []Person, text, project string) (Person, error) {
	var active, exact []Person
	for _, person := range found {
		if !person.Active {
			continue
		}
		active = append(active, person)
		if same(person.Email, text) || same(person.Name, text) {
			exact = append(exact, person)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) == 0 && len(active) == 1:
		return active[0], nil
	case len(active) == 0:
		return Person{}, errs.NotFoundf("nobody who can be given issues in %s matches %s", project, util.PythonRepr(text)).
			WithHint("give the start of their name, or their email, as Jira shows it")
	}
	several := exact
	if len(several) == 0 {
		several = active
	}
	var names []string
	for _, person := range several[:min(peopleNamed, len(several))] {
		names = append(names, person.Name)
	}
	more := ""
	if len(several) > peopleNamed {
		more = ", ..."
	}
	return Person{}, errs.Ambiguousf("%d people who can be given issues in %s match %s", len(several), project, util.PythonRepr(text)).
		WithHint("give more of the name, or the email: %s%s", strings.Join(names, ", "), more)
}

// readFor is what planning asked for one issue takes, read from source: the person, the
// moves it can make when it is to move, and its comments when one is to be added.
func readFor(ctx context.Context, source Source, issue Issue, wanted Asked, me *Person, people map[string]Person) (Known, error) {
	known := Known{Assignee: me}
	var err error
	if me == nil {
		if known.Assignee, err = personFor(ctx, source, issue, wanted, people); err != nil {
			return Known{}, err
		}
	}
	if wanted.Status != nil && !same(issue.Status, *wanted.Status) {
		if known.Transitions, err = source.Transitions(ctx, issue.Key); err != nil {
			return Known{}, err
		}
	}
	if wanted.Comment != nil {
		if known.Comments, err = source.Comments(ctx, issue.Key); err != nil {
			return Known{}, err
		}
	}
	return known, nil
}

// personFor is the person asked for by name, as the issue's project knows them, or nil
// when none was. One search a project: who can be given issues is the project's to say.
func personFor(ctx context.Context, source Source, issue Issue, wanted Asked, people map[string]Person) (*Person, error) {
	if wanted.Assignee == nil || *wanted.Assignee == "" {
		return nil, nil
	}
	person, known := people[issue.Project]
	if !known {
		found, err := source.Assignable(ctx, issue.Project, *wanted.Assignee)
		if err != nil {
			return nil, err
		}
		if person, err = Chosen(found, *wanted.Assignee, issue.Project); err != nil {
			return nil, err
		}
		people[issue.Project] = person
	}
	return &person, nil
}

// assigned is the issue given to the person asked for, or to nobody, unless they have it:
// nil when nothing changes.
func assigned(issue Issue, wanted Asked, person *Person) (*made, error) {
	if wanted.Assignee == nil && !wanted.Me {
		return nil, nil
	}
	account := ""
	var name any
	switch {
	case wanted.Assignee != nil && *wanted.Assignee == "":
		// Nobody: no account, and no name.
	case person == nil:
		// A library caller's own mistake.
		return nil, errors.New("the person asked for has to be found before the change is planned")
	default:
		account, name = person.AccountID, person.Name
	}
	if account == issue.AssigneeID {
		return nil, nil
	}
	return &made{
		changes.Change{Field: "assignee", Before: orNothing(issue.Assignee), After: name},
		Step{"assignee", httpx.Object{"accountId": orNothing(account)}},
	}, nil
}

// labelled is the labels to take away that the issue has, and those to add that it has
// not: nil when there are neither.
func labelled(issue Issue, wanted Asked) *made {
	before := append([]string{}, issue.Labels...)
	var removed, added []string
	for _, label := range wanted.RemoveLabels {
		if slices.Contains(before, label) {
			removed = append(removed, label)
		}
	}
	for _, label := range wanted.AddLabels {
		if !slices.Contains(before, label) {
			added = append(added, label)
		}
	}
	if len(removed) == 0 && len(added) == 0 {
		return nil
	}
	after := []string{}
	for _, label := range before {
		if !slices.Contains(removed, label) {
			after = append(after, label)
		}
	}
	after = append(after, added...)
	// Each label is its own operation, so a label someone else adds meanwhile is kept.
	operations := []any{}
	for _, label := range removed {
		operations = append(operations, httpx.Object{"remove": label})
	}
	for _, label := range added {
		operations = append(operations, httpx.Object{"add": label})
	}
	return &made{
		changes.Change{Field: "labels", Before: before, After: after},
		Step{"labels", httpx.Object{"update": httpx.Object{"labels": operations}}},
	}
}

// moved is the transition that takes the issue to the status asked for, unless it is
// there: nil when it is, or no status was asked for.
func moved(issue Issue, wanted Asked, transitions []Transition) (*made, error) {
	if wanted.Status == nil || same(issue.Status, *wanted.Status) {
		return nil, nil
	}
	move, err := moveTo(issue, *wanted.Status, wanted.Via, transitions)
	if err != nil {
		return nil, err
	}
	if len(move.Needs) > 0 {
		return nil, errs.Inputf("%s: %s will not go without %s", issue.Key, move.Name, strings.Join(move.Needs, ", ")).
			WithHint("make that move in Jira, where its screen asks for them")
	}
	return &made{
		changes.Change{Field: "status", Before: issue.Status, After: move.To},
		Step{"status", httpx.Object{"transition": httpx.Object{"id": move.ID}}},
	}, nil
}

// moveTo is the one transition that leads to status, by the name via when one is given.
func moveTo(issue Issue, status string, via *string, transitions []Transition) (Transition, error) {
	var leading []Transition
	for _, move := range transitions {
		if same(move.To, status) && (via == nil || same(move.Name, *via)) {
			leading = append(leading, move)
		}
	}
	if len(leading) == 1 {
		return leading[0], nil
	}
	by := ""
	if via != nil {
		by = " by " + *via
	}
	if len(leading) > 0 {
		var names []string
		for _, move := range leading {
			names = append(names, move.Name)
		}
		return Transition{}, errs.Ambiguousf("%d transitions take %s from %s to %s%s", len(leading), issue.Key, issue.Status, status, by).
			WithHint("say which to take: %s", strings.Join(names, ", "))
	}
	hint := "nothing moves it from there for this account: that takes Transition Issues in the project, and a workflow that allows it"
	if len(transitions) > 0 {
		var ways []string
		for _, move := range transitions {
			ways = append(ways, move.To+" (by "+move.Name+")")
		}
		hint = "from there it can go to: " + strings.Join(ways, ", ")
	}
	return Transition{}, errs.Inputf("%s cannot go from %s to %s%s", issue.Key, issue.Status, status, by).WithHint("%s", hint)
}

// commented is the comment, unless one says exactly this already: a comment cannot be
// taken back, so a second run adds no second one. nil when nothing is to be said.
func commented(wanted Asked, comments []string) (*made, error) {
	if wanted.Comment == nil || slices.Contains(comments, *wanted.Comment) {
		return nil, nil
	}
	document, err := atlassian.DocumentFromText(*wanted.Comment)
	if err != nil {
		return nil, err
	}
	return &made{
		changes.Change{Field: "comment", Before: nil, After: *wanted.Comment},
		Step{"comment", httpx.Object{"body": document}},
	}, nil
}

// same reports whether two names are one, whatever the case of their letters (A to Z
// only).
func same(first, second string) bool {
	return util.ASCIILower(util.PythonStrip(first)) == util.ASCIILower(util.PythonStrip(second))
}

// lineOf is value trimmed, when it is one line of text; nil when it was not given.
func lineOf(value *string, what string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	text := util.PythonStrip(*value)
	if control.MatchString(text) {
		return nil, errs.Inputf("%s is one line of text", what)
	}
	return &text, nil
}

// nameOf is a name trimmed, when there is one line of it; nil when it was not given.
func nameOf(value *string, what string) (*string, error) {
	text, err := lineOf(value, what)
	if err != nil || text == nil {
		return nil, err
	}
	if *text == "" {
		return nil, errs.Inputf("%s cannot be empty", what)
	}
	return text, nil
}

// labelsOf is the labels, trimmed, once each in the order given. Jira's labels are single
// words.
func labelsOf(labels []string) ([]string, error) {
	var cleaned []string
	for _, label := range labels {
		text, err := lineOf(&label, "a label")
		switch {
		case err != nil:
			return nil, err
		case *text == "":
			return nil, errs.Inputf("a label cannot be empty")
		case strings.ContainsFunc(*text, util.PythonSpace):
			return nil, errs.Inputf("a label has no spaces in it: %s", util.PythonRepr(*text))
		case utf8.RuneCountInString(*text) > labelLength:
			return nil, errs.Inputf("a label is %d characters at most", labelLength)
		}
		if !slices.Contains(cleaned, *text) {
			cleaned = append(cleaned, *text)
		}
	}
	return cleaned, nil
}

// commentOf is a comment as it is sent and compared: its lines with something in them,
// each trimmed. nil when it was not given.
func commentOf(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	lines := atlassian.TextLines(*value)
	if len(lines) == 0 {
		return nil, errs.Inputf("a comment cannot be empty")
	}
	if slices.ContainsFunc(lines, unprinted.MatchString) {
		return nil, errs.Inputf("a comment is text: it cannot hold control characters")
	}
	text := strings.Join(lines, "\n")
	return &text, nil
}

// orNothing is text, or nothing (null to Jira and in JSON) when it is empty.
func orNothing(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// Blank reports whether text is nothing once it is trimmed as Check trims it. A blank
// name asks for nobody, so whoever takes a name from a person looks before passing it on.
func Blank(text string) bool { return util.PythonStrip(text) == "" }
