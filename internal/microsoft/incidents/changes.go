package incidents

import (
	"context"
	"slices"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Changing an incident: who has it, where it stands, what it was, its tags and comments.
//
// PlanFor compares what is asked with the incident as it stands and gives only the
// difference: the changes a person is shown, the body of the one PATCH that makes them, and
// a comment to add. So asking twice changes nothing the second time, and a dry run shows
// what a real one would send. CarryOut then makes each plan's changes through a client, or
// only says what it would do, by the rules everything that changes a tenant shares
// (core/changes).
//
// What Graph takes is in its reference for updating an incident. Which determinations a
// classification takes is in Defender XDR's own reference: the portal offers the two as one
// choice, so one is never given here without the other.

// NotSet is Graph's value for a classification, or a determination, that has not been set.
const NotSet = "unknown"

// Resolved and Redirected are Graph's statuses for an incident that is closed, and for one
// that was merged into another.
const (
	Resolved   = "resolved"
	Redirected = "redirected"
)

// Named is what a person types, and Graph's value for it.
type Named struct {
	Typed string
	Graph string
}

// Classifications are what a person types, and Graph's value, in the order they are
// offered. "not-set" takes a classification away.
var Classifications = []Named{
	{"true-positive", "truePositive"},
	{"informational", "informationalExpectedActivity"},
	{"false-positive", "falsePositive"},
	{"not-set", NotSet},
}

// Determinations are the determinations each classification takes, as the Defender portal
// offers them.
var Determinations = map[string][]string{
	"truePositive": {"multiStagedAttack", "maliciousUserActivity", "compromisedAccount", "malware", "phishing",
		"unwantedSoftware", "other"},
	"informationalExpectedActivity": {"securityTesting", "lineOfBusinessApplication", "confirmedActivity", "other"},
	"falsePositive":                 {"notMalicious", "notEnoughDataToValidate", "other"},
}

// GivenStatuses are the statuses a person may give an incident. Graph has two more:
// redirected, which it gives an incident merged into another, and awaitingAction, which
// only Defender Experts set.
var GivenStatuses = []Named{{"active", "active"}, {"in-progress", "inProgress"}, {"resolved", Resolved}}

// sendOrder is the order a PATCH's properties are written in.
var sendOrder = []string{"assignedTo", "status", "classification", "determination", "resolvingComment", "customTags"}

// Asked is what to make of an incident, in Graph's values. Each part is nil, or empty,
// when it is to be left alone; an AssignedTo of "" assigns the incident to nobody.
type Asked struct {
	AssignedTo       *string
	Status           *string
	Classification   *string
	Determination    *string
	ResolvingComment *string
	AddTags          []string
	RemoveTags       []string
	Comment          *string
}

// nothing reports whether no part of what is asked was given.
func (a Asked) nothing() bool {
	return a.AssignedTo == nil && a.Status == nil && a.Classification == nil && a.Determination == nil &&
		a.ResolvingComment == nil && len(a.AddTags) == 0 && len(a.RemoveTags) == 0 && a.Comment == nil
}

// Plan is what would change about one incident: the changes (assigned_to, status,
// classification, determination, resolving_comment, tags or comment), the body of the
// PATCH that makes them (empty when there is nothing to send), and a comment to add (empty
// for none). Problem says why an incident cannot be changed at all (it was merged into
// another).
type Plan struct {
	changes.Plan
	Incident Incident
	Body     yamltext.Ordered
	Comment  string
}

// Outcome is a plan, and what became of it: to change, changed, as asked already, failed,
// not attempted, or the plan's problem.
type Outcome = changes.Outcome[Plan]

// Changer is what CarryOut needs of a client: a way to make one plan's changes.
type Changer interface {
	// Change makes the changes planned holds.
	Change(ctx context.Context, planned Plan) error
}

// Typed is one of Graph's values as a person types it: multiStagedAttack is
// multi-staged-attack.
func Typed(value string) string {
	var typed strings.Builder
	for index, char := range value {
		if index > 0 && char >= 'A' && char <= 'Z' {
			typed.WriteByte('-')
		}
		typed.WriteRune(char)
	}
	return strings.ToLower(typed.String())
}

// StatusNamed is Graph's status for the one a person typed. An Input error for one that
// cannot be given.
func StatusNamed(name string) (string, error) {
	if status, ok := graphValue(GivenStatuses, typedName(name)); ok {
		return status, nil
	}
	return "", errs.Inputf("unknown status %s", util.PythonRepr(name)).
		WithHint("use one of %s", strings.Join(typedNames(GivenStatuses), ", "))
}

// Classified is Graph's classification and determination for the two a person typed (no
// determination is nil). "not-set" takes none; every other classification needs one of its
// own.
func Classified(name string, determination *string) (string, string, error) {
	classification, ok := graphValue(Classifications, typedName(name))
	if !ok {
		return "", "", errs.Inputf("unknown classification %s", util.PythonRepr(name)).
			WithHint("use one of %s", strings.Join(typedNames(Classifications), ", "))
	}
	if classification == NotSet {
		if determination != nil {
			return "", "", errs.Inputf("not-set takes no determination")
		}
		return NotSet, NotSet, nil
	}
	var allowed []Named
	for _, value := range Determinations[classification] {
		allowed = append(allowed, Named{Typed(value), value})
	}
	hint := typedName(name) + " takes one of " + strings.Join(typedNames(allowed), ", ")
	if determination == nil {
		return "", "", errs.Inputf("a classification needs its determination").WithHint("%s", hint)
	}
	found, ok := graphValue(allowed, typedName(*determination))
	if !ok {
		return "", "", errs.Inputf("%s is not a determination of %s", util.PythonRepr(*determination), typedName(name)).
			WithHint("%s", hint)
	}
	return classification, found, nil
}

// Check is asked with its text trimmed, once it is something Graph would take. An Input
// error for nothing asked, a value that is not one, or parts that do not go together.
func Check(asked Asked) (Asked, error) {
	if asked.nothing() {
		return Asked{}, errs.Inputf("nothing to change")
	}
	cleaned, err := clean(asked)
	if err != nil {
		return Asked{}, err
	}
	if cleaned.Status != nil && !slices.ContainsFunc(GivenStatuses, func(given Named) bool { return given.Graph == *cleaned.Status }) {
		return Asked{}, errs.Inputf("an incident cannot be given the status %s", util.PythonRepr(*cleaned.Status))
	}
	if err := checkClassification(cleaned); err != nil {
		return Asked{}, err
	}
	if cleaned.ResolvingComment != nil && (cleaned.Status == nil || *cleaned.Status != Resolved) {
		return Asked{}, errs.Inputf("only an incident being resolved takes the reason it was resolved")
	}
	var both []string
	for _, tag := range cleaned.AddTags {
		if slices.Contains(cleaned.RemoveTags, tag) {
			both = append(both, tag)
		}
	}
	if len(both) > 0 {
		return Asked{}, errs.Inputf("a tag cannot be both added and removed: %s", strings.Join(both, ", "))
	}
	return cleaned, nil
}

// PlanFor is what asked (checked first) would change about incident as it stands.
func PlanFor(incident Incident, asked Asked) (Plan, error) {
	wanted, err := Check(asked)
	if err != nil {
		return Plan{}, err
	}
	if incident.Status == Redirected {
		into := incident.RedirectedTo
		if into == "" {
			into = "another incident"
		}
		return Plan{Plan: changes.Plan{Problem: "merged into " + into}, Incident: incident}, nil
	}
	var planned []changes.Change
	differing := map[string]any{}
	for _, one := range parts(incident, wanted) {
		if one.differs {
			planned = append(planned, changes.Change{Field: one.field, Before: one.before, After: one.after})
			differing[one.sent] = one.after
		}
	}
	_, classification := differing["classification"]
	_, determination := differing["determination"]
	if classification || determination {
		// The two are one choice, so Graph is sent both whenever either changes.
		differing["classification"] = *wanted.Classification
		differing["determination"] = orElse(wanted.Determination, NotSet)
	}
	body := yamltext.Ordered{}
	for _, name := range sendOrder {
		if value, changed := differing[name]; changed {
			body = append(body, yamltext.Pair{Key: name, Value: value})
		}
	}
	comment := ""
	if wanted.Comment != nil && !said(incident, *wanted.Comment) {
		comment = *wanted.Comment
		planned = append(planned, changes.Change{Field: "comment", Before: nil, After: comment})
	}
	return Plan{Plan: changes.Plan{Changes: planned}, Incident: incident, Body: body, Comment: comment}, nil
}

// CarryOut is what became of each of plans, in order, and the error that stopped the
// changes if one did. Nothing is changed unless write, and nothing at all when more
// incidents would change than limit: that is the error returned last. After a failure the
// rest are not attempted.
func CarryOut(ctx context.Context, client Changer, plans []Plan, write bool, limit int) ([]Outcome, *errs.Error, error) {
	change := func(planned Plan) error { return client.Change(ctx, planned) }
	return changes.CarryOut(plans, change, write, "incidents", limit)
}

// part is one thing asked about: its name, the property Graph calls it, its value as the
// incident has it and as it was asked for, and whether the two differ.
type part struct {
	field   string
	sent    string
	before  any
	after   any
	differs bool
}

// parts is each thing asked about. Something not asked about is not here.
func parts(incident Incident, wanted Asked) []part {
	var found []part
	if wanted.AssignedTo != nil {
		owner, askedFor := incident.AssignedTo, *wanted.AssignedTo
		if util.ASCIILower(owner) == util.ASCIILower(askedFor) {
			askedFor = owner // the same name, whatever the case of its letters
		}
		found = append(found, part{"assigned_to", "assignedTo", orNil(owner), orNil(askedFor), owner != askedFor})
	}
	if wanted.Status != nil {
		found = append(found, part{"status", "status", incident.Status, *wanted.Status, incident.Status != *wanted.Status})
	}
	if wanted.Classification != nil {
		classification := orText(incident.Classification, NotSet)
		found = append(found, part{"classification", "classification", classification, *wanted.Classification,
			classification != *wanted.Classification})
		determination, askedFor := orText(incident.Determination, NotSet), orElse(wanted.Determination, NotSet)
		found = append(found, part{"determination", "determination", determination, askedFor, determination != askedFor})
	}
	if wanted.ResolvingComment != nil {
		reason := util.PythonStrip(incident.ResolvingComment)
		found = append(found, part{"resolving_comment", "resolvingComment", orNil(reason), *wanted.ResolvingComment,
			reason != *wanted.ResolvingComment})
	}
	if len(wanted.AddTags) > 0 || len(wanted.RemoveTags) > 0 {
		// Never nil: a list with nothing in it is sent as [], which takes the last tag away.
		before := append([]string{}, incident.CustomTags...)
		after := tagged(before, wanted)
		found = append(found, part{"tags", "customTags", before, after, !slices.Equal(before, after)})
	}
	return found
}

// tagged is tags without those to remove, then those to add that are not there.
func tagged(tags []string, wanted Asked) []string {
	kept := []string{}
	for _, tag := range tags {
		if !slices.Contains(wanted.RemoveTags, tag) {
			kept = append(kept, tag)
		}
	}
	for _, tag := range wanted.AddTags {
		if !slices.Contains(kept, tag) {
			kept = append(kept, tag)
		}
	}
	return kept
}

// said reports whether incident has a comment saying exactly comment already: a comment
// cannot be taken back, so a second run adds no second one.
func said(incident Incident, comment string) bool {
	return slices.ContainsFunc(incident.Comments, func(there string) bool { return util.PythonStrip(there) == comment })
}

// clean is asked with its text trimmed: an Input error for text that is empty, or is more
// than the one line it has to be.
func clean(asked Asked) (Asked, error) {
	cleaned := asked
	var err error
	if asked.AssignedTo != nil {
		var owner string
		if owner, err = oneLine(*asked.AssignedTo, "an owner"); err != nil {
			return Asked{}, err
		}
		cleaned.AssignedTo = &owner
	}
	if cleaned.ResolvingComment, err = someText(asked.ResolvingComment, "the reason an incident was resolved"); err != nil {
		return Asked{}, err
	}
	if cleaned.AddTags, err = cleanTags(asked.AddTags); err != nil {
		return Asked{}, err
	}
	if cleaned.RemoveTags, err = cleanTags(asked.RemoveTags); err != nil {
		return Asked{}, err
	}
	if cleaned.Comment, err = someText(asked.Comment, "a comment"); err != nil {
		return Asked{}, err
	}
	return cleaned, nil
}

// checkClassification holds a classification and its determination together, as the
// portal offers them.
func checkClassification(asked Asked) error {
	if asked.Classification == nil {
		if asked.Determination != nil {
			return errs.Inputf("a determination needs its classification")
		}
		return nil
	}
	classification := *asked.Classification
	if classification == NotSet {
		if asked.Determination != nil && *asked.Determination != NotSet {
			return errs.Inputf("an incident with no classification has no determination")
		}
		return nil
	}
	allowed, known := Determinations[classification]
	if !known {
		return errs.Inputf("unknown classification %s", util.PythonRepr(classification))
	}
	hint := "it takes one of " + strings.Join(allowed, ", ")
	if asked.Determination == nil {
		return errs.Inputf("%s needs its determination", classification).WithHint("%s", hint)
	}
	if !slices.Contains(allowed, *asked.Determination) {
		return errs.Inputf("%s is not a determination of %s", util.PythonRepr(*asked.Determination), classification).
			WithHint("%s", hint)
	}
	return nil
}

// oneLine is value trimmed, when it is one line of text.
func oneLine(value, what string) (string, error) {
	trimmed := util.PythonStrip(value)
	for _, char := range trimmed {
		if char < 0x20 || char == 0x7f {
			return "", errs.Inputf("%s is one line of text", what)
		}
	}
	return trimmed, nil
}

// someText is value trimmed, when there is something in it; nil when it was not given.
func someText(value *string, what string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	trimmed := util.PythonStrip(*value)
	if trimmed == "" {
		return nil, errs.Inputf("%s cannot be empty", what)
	}
	return &trimmed, nil
}

// cleanTags is the tags, trimmed, once each in the order given.
func cleanTags(given []string) ([]string, error) {
	var cleaned []string
	for _, tag := range given {
		trimmed, err := oneLine(tag, "a tag")
		if err != nil {
			return nil, err
		}
		if trimmed == "" {
			return nil, errs.Inputf("a tag cannot be empty")
		}
		if !slices.Contains(cleaned, trimmed) {
			cleaned = append(cleaned, trimmed)
		}
	}
	return cleaned, nil
}

// Blank reports whether text has nothing in it once it is trimmed as Check trims what is
// asked: a command says so before taking an owner of spaces for nobody.
func Blank(text string) bool { return util.PythonStrip(text) == "" }

// typedName is a name as a person typed it, trimmed and in lower case, to look it up by. A
// dotted capital I is lowered to an i and its dot, as the Python ldo lowers it, so it is
// never taken for the plain letter.
func typedName(name string) string {
	return strings.ToLower(strings.ReplaceAll(util.PythonStrip(name), "\u0130", "i\u0307"))
}

// typedNames is what a person types for each of named, in order.
func typedNames(named []Named) []string {
	names := make([]string, len(named))
	for index, one := range named {
		names[index] = one.Typed
	}
	return names
}

// graphValue is Graph's value for what a person typed, and whether it is one of named.
func graphValue(named []Named, typed string) (string, bool) {
	for _, one := range named {
		if one.Typed == typed {
			return one.Graph, true
		}
	}
	return "", false
}

// orNil is text, or nothing when it is empty.
func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// orText is text, or fallback when it is empty.
func orText(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}

// orElse is the text given, or fallback when none was, or it is empty.
func orElse(given *string, fallback string) string {
	if given == nil {
		return fallback
	}
	return orText(*given, fallback)
}
