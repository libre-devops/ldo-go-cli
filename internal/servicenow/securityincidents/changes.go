package securityincidents

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Raising a security incident: what it would be made with, and making it.
//
// Read checks every value given against the fields the instance defines for a security
// incident, turning labels and names into what ServiceNow stores, before anything is sent.
// An open security incident with the same short description already is the one asked for, so
// raising it again makes no second one. CarryOut then makes it, or only says what it would
// make, by the rules everything that changes a site shares (core/changes).

// ShortDescription is the field a security incident is told from another by.
const ShortDescription = "short_description"

// A field whose choices depend on another's value, and that other field.
const (
	dependent = "subcategory"
	parent    = "category"
)

var fieldName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Given is a field and the value to give it, as a person wrote it (severity, High).
type Given struct{ Name, Text string }

// Asked is a security incident to raise: its short description, and the other fields to
// give it, in the order given.
type Asked struct {
	ShortDescription string
	Values           []Given
}

// Plan is what raising would do: the security incident's fields, as the changes a person is
// shown and as the Body ServiceNow is sent. Existing is the open one that has the short
// description already, when there is one: then nothing is raised.
type Plan struct {
	changes.Plan
	ShortDescription string
	Body             map[string]string
	Existing         *SecurityIncident
}

// Outcome is a plan, and what became of it: to change, changed, as asked already or failed.
type Outcome = changes.Outcome[Plan]

// Read is the plan for asked: every value checked and turned into what is stored, and any
// open security incident with the same short description found.
func Read(ctx context.Context, client *Client, asked Asked) (Plan, error) {
	all, err := client.Fields(ctx)
	if err != nil {
		return Plan{}, err
	}
	defined := make(map[string]Field, len(all))
	names := make([]string, len(all))
	for index, one := range all {
		defined[one.Name], names[index] = one, one.Name
	}
	short, err := shortDescription(asked.ShortDescription, defined[ShortDescription].MaxLength)
	if err != nil {
		return Plan{}, err
	}
	values, err := inOrder(asked.Values, names)
	if err != nil {
		return Plan{}, err
	}
	planned := Plan{ShortDescription: short, Body: map[string]string{ShortDescription: short}}
	planned.Changes = []changes.Change{{Field: ShortDescription, After: short}}
	for _, one := range values {
		dependsOn := ""
		if one.Name == dependent {
			dependsOn = planned.Body[parent]
		}
		stored, shown, err := Resolve(ctx, defined[one.Name], one.Text, client, dependsOn)
		if err != nil {
			return Plan{}, err
		}
		planned.Body[one.Name] = stored
		planned.Changes = append(planned.Changes, changes.Change{Field: one.Name, After: shown})
	}
	if err := checkAssignee(ctx, client, planned); err != nil {
		return Plan{}, err
	}
	existing, err := client.OpenWith(ctx, short)
	if err != nil {
		return Plan{}, err
	}
	if existing != nil {
		return Plan{ShortDescription: short, Existing: existing}, nil
	}
	return planned, nil
}

// CarryOut is what became of planned, the security incident made, when one was, and the
// service's error that stopped it if one did.
func CarryOut(ctx context.Context, client *Client, planned Plan, write bool) (Outcome, *SecurityIncident, *errs.Error, error) {
	var made *SecurityIncident
	outcomes, stopped, err := changes.CarryOut([]Plan{planned}, func(one Plan) error {
		created, err := client.Create(ctx, one.Body)
		if err == nil {
			made = &created
		}
		return err
	}, write, "security incidents", 1)
	if err != nil {
		return Outcome{}, nil, nil, err
	}
	return outcomes[0], made, stopped, nil
}

// checkAssignee refuses a person who is not in the assignment group given with them: the
// instance would refuse the security incident for it, after the rest was checked.
func checkAssignee(ctx context.Context, client *Client, planned Plan) error {
	user, group := planned.Body["assigned_to"], planned.Body["assignment_group"]
	if user == "" || group == "" {
		return nil
	}
	member, err := client.IsMember(ctx, user, group)
	if err != nil || member {
		return err
	}
	shown := map[string]string{}
	for _, change := range planned.Changes {
		shown[change.Field] = fmt.Sprint(change.After)
	}
	return errs.Inputf("%s is not a member of %s", shown["assigned_to"], shown["assignment_group"]).
		WithHint("assign someone in the group, or leave assigned_to out for the group to pick it up")
}

// shortDescription is text on one line, trimmed, and no longer than the field takes
// (longest, or 0 for no limit).
func shortDescription(text string, longest int) (string, error) {
	short := strings.Join(strings.FieldsFunc(text, util.PythonSpace), " ")
	if short == "" {
		return "", errs.Inputf("a security incident needs a short description")
	}
	if length := utf8.RuneCountInString(short); longest > 0 && length > longest {
		return "", errs.Inputf("the short description has %d characters; it takes %d at most", length, longest).
			WithHint("put the rest in --description")
	}
	return short, nil
}

// inOrder is the fields given, each once and each one a security incident has, with the one
// whose choices depend on another last.
func inOrder(values []Given, names []string) ([]Given, error) {
	places := map[string]int{}
	for place, one := range values {
		if err := checkName(one.Name, names); err != nil {
			return nil, err
		}
		if _, twice := places[one.Name]; twice {
			return nil, errs.Inputf("%s is given twice", one.Name)
		}
		places[one.Name] = place
	}
	ordered := slices.Clone(values)
	place, given := places[dependent]
	if !given {
		return ordered, nil
	}
	if _, given := places[parent]; !given {
		// A subcategory's value means one thing in one category and another in the next (35
		// is spear phishing, or unauthorised monitoring), so it needs its own.
		return nil, errs.Inputf("%s depends on %s: set %s too", dependent, parent, parent)
	}
	return append(slices.Delete(ordered, place, place+1), values[place]), nil
}

// checkName refuses a name that is not one of a security incident's fields.
func checkName(name string, names []string) error {
	if name == ShortDescription {
		return errs.Inputf("give the short description as the first argument, not as a field")
	}
	if !fieldName.MatchString(name) || !slices.Contains(names, name) {
		return errs.Inputf("a security incident has no field %s", util.PythonRepr(name)).
			WithHint("%s%s lists them, with what each takes", didYouMean(name, names), brand.Suggest("snow sir fields"))
	}
	return nil
}
