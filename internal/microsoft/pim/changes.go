package pim

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// Activating and deactivating a role of one's own through PIM.
//
// PlanChange compares what is asked with a role as it stands for whoever is signed in
// (Standing) and gives the change a person is shown and the request that makes it. A role
// active already is left alone, and so is one whose activation is waiting for approval,
// so asking twice sends nothing the second time. What the role's settings ask of an
// activation that can be checked here is checked before anything is sent: how long it may
// last, and whether it wants a ticket. CarryOut then sends each plan's request through a
// client, or only says what it would do, by the rules everything that changes a tenant
// shares (core/changes).
//
// Only the signed-in user's own roles: the request names them as its principal, and
// nothing here assigns a role to anyone or approves a request.
//
// What Microsoft documents, and what it does not: the request that activates a role has
// an example in each API's reference. The one that deactivates is named there without
// one, so its body here follows the properties the reference lists. MFA and a Conditional
// Access authentication context are the service's to enforce: a request it refuses for
// want of either is explained, not answered.

const (
	// Waiting is what became of a role, beside the words every change shares: its
	// activation was asked for and an approver has yet to answer.
	Waiting = "waiting for approval"
	// AssignedOutright and TooSoon are why a role that is held cannot be deactivated.
	AssignedOutright = "assigned outright, not activated"
	TooSoon          = "activated less than five minutes ago"
	// JustEnded is why a role that is not held cannot be activated yet.
	JustEnded = "deactivated too recently to be activated again"
)

// Microsoft refuses to deactivate a role in its first five minutes.
const settle = 5 * time.Minute

// maxSpan is the longest span a time.Duration holds.
const maxSpan = time.Duration(1<<63 - 1)

var (
	isoSpan = regexp.MustCompile(`^(?i)P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	// The control characters a line of text cannot hold.
	control = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// What a request can come back as that says it will not happen. A deactivation that worked
// comes back revoked, since it is the role that was.
var refusedStatuses = map[string]bool{
	"denied": true, "admindenied": true, "failed": true, "failedasresourceislocked": true,
	"canceled": true, "revoked": true, "timedout": true, "invalid": true,
}

// What it comes back as while an approver has yet to answer.
var waitingStatuses = map[string]bool{"pendingapproval": true, "pendingadmindecision": true}

// refusals are what the service says when it refuses a request, and what to do about
// each. Microsoft's reference lists none of these: they are what its answers have been
// seen to hold, and are only ever used to add a hint to the error it gave.
var refusals = []struct{ marker, hint string }{
	{"MfaRule", "the role wants MFA, and this sign-in has not done it: sign in again with MFA, then run this again"},
	{"AcrsValidationFailed", "the role wants a Conditional Access authentication context, which cannot be given from here: " +
		"activate it in the portal"},
	{"ActiveDurationTooShort", "a role cannot be deactivated in its first five minutes: try again shortly"},
	{"RoleAssignmentExists", "the role is active already, or was deactivated moments ago: try again in a few minutes"},
	{"PendingRoleAssignmentRequest", "a request for this role is waiting already"},
	{"JustificationRule", "the role wants a reason it will accept"},
	{"TicketingRule", "the role wants a ticket: give its number with --ticket"},
	{"ExpirationRule", "the role will not be active for that long: give less with --for"},
}

// Asked is what to do with a role: activate it, or (Deactivate) deactivate it.
//
// An activation says why (Reason), and may say for how long (Duration: left nil, it is
// the longest the role allows) and under which ticket (Ticket, in TicketSystem). A
// deactivation says none of them.
type Asked struct {
	Deactivate   bool
	Reason       string
	Duration     *time.Duration
	Ticket       string
	TicketSystem string
}

// Plan is what would change about one role: the changes a person is shown (its state, and
// for an activation its duration, as ISO 8601) and the Body the API is sent to make them.
// Problem says why a role that is not as asked is left alone all the same: its activation
// is waiting for approval, or it is held in a way that cannot be deactivated. Notes are
// what a person should know before the request goes: that the role needs approval, MFA or
// an authentication context.
type Plan struct {
	changes.Plan
	Standing Standing
	Body     map[string]any
	Notes    []string
}

// Outcome is a plan, and what became of it: to change, changed, as asked already, waiting
// for approval, failed, not attempted, or the plan's problem.
type Outcome = changes.Outcome[Plan]

// Changer is what CarryOut needs of a client: a way to send one plan's request, which
// gives the status it came back with.
type Changer interface {
	Change(ctx context.Context, planned Plan) (string, error)
}

// Principal is the object id of whoever token is for: the one person whose roles a
// request made with it can activate. A Config error for an app's token, which has no
// roles to activate, or one that does not say who it is for.
func Principal(token microsoft.DecodedToken) (string, error) {
	if token.IdentityType() == "app" {
		return "", errs.Configf("this profile signs in as an app, which has no roles of its own to activate").
			WithHint("use a profile that signs in as you")
	}
	if !util.IsGUID(token.ObjectID()) {
		return "", errs.Configf("the sign-in's token does not say who it is for").
			WithHint("use a profile that signs in as you")
	}
	return strings.ToLower(util.PythonStrip(token.ObjectID())), nil
}

// Duration is how long to activate a role for, as a person gives it: 8h, 30m, 1h30m, or
// ISO 8601 as the role's settings show it (PT8H). An Input error for anything else, and
// for a number with no unit.
func Duration(text string) (time.Duration, error) {
	value := util.PythonStrip(text)
	if isDigits(value) {
		return 0, errs.Inputf("%s has no unit", util.PythonRepr(text)).WithHint("use e.g. 8h, 30m or 1h30m")
	}
	if span, ok := iso(value); ok && span != 0 {
		return span, nil
	}
	return util.ParseDuration(value)
}

// Check is asked with its text trimmed, once it is something a request can carry. An
// Input error for an activation with no reason, for text that is not one line, for a
// duration that is not whole minutes, and for a deactivation given what only an
// activation takes.
func Check(asked Asked) (Asked, error) {
	if asked.Deactivate {
		if asked.Reason != "" || asked.Duration != nil || asked.Ticket != "" || asked.TicketSystem != "" {
			return Asked{}, errs.Inputf("only an activation takes a reason, a duration or a ticket")
		}
		return asked, nil
	}
	cleaned := asked
	var err error
	if cleaned.Reason, err = line(asked.Reason, "a reason"); err != nil {
		return Asked{}, err
	}
	if cleaned.Ticket, err = line(asked.Ticket, "a ticket's number"); err != nil {
		return Asked{}, err
	}
	if cleaned.TicketSystem, err = line(asked.TicketSystem, "a ticket system's name"); err != nil {
		return Asked{}, err
	}
	if cleaned.Reason == "" {
		return Asked{}, errs.Inputf("an activation says why").WithHint("give the reason with --reason")
	}
	if cleaned.TicketSystem != "" && cleaned.Ticket == "" {
		return Asked{}, errs.Inputf("a ticket system is named only with the ticket's number")
	}
	if span := cleaned.Duration; span != nil && (*span < time.Minute || *span%time.Minute != 0) {
		return Asked{}, errs.Inputf("a role is activated for whole minutes").WithHint("use e.g. 8h, 30m or 1h30m")
	}
	return cleaned, nil
}

// PlanChange is what asked (checked first) would change about a role as it stands.
//
// principalID is the signed-in user's object id, whom the request names. now is when the
// activation starts, and what a deactivation's five minutes are counted to. An Input
// error when the activation cannot be as asked: longer than the role allows, or without
// the ticket it wants. A NotFound error for a role the person neither holds nor can
// activate.
func PlanChange(standing Standing, asked Asked, principalID string, now time.Time) (Plan, error) {
	wanted, err := Check(asked)
	if err != nil {
		return Plan{}, err
	}
	me, err := util.RequireGUID(principalID, "an object id")
	if err != nil {
		return Plan{}, err
	}
	if standing.Eligible == nil && standing.Active == nil {
		return Plan{}, errs.NotFoundf("you neither hold nor can activate %s", standing.Name())
	}
	if wanted.Deactivate {
		return deactivation(standing, me, now)
	}
	return activation(standing, wanted, me, now)
}

// CarryOut is what became of each of plans, in order, and the error that stopped the
// requests if one did. Nothing is sent unless write, and nothing at all when more roles
// would change than limit: that is the error returned last. A request that comes back
// waiting for approval gives its role Waiting rather than changed; one that comes back
// refused is a failure, and the rest are not attempted.
func CarryOut(ctx context.Context, client Changer, plans []Plan, write bool, limit int) ([]Outcome, *errs.Error, error) {
	// Each plan goes with its place in the list, to know which answer is whose.
	numbered := make([]numberedPlan, len(plans))
	for index, planned := range plans {
		numbered[index] = numberedPlan{planned, index}
	}
	answers := map[int]string{}
	send := func(one numberedPlan) error {
		status, err := client.Change(ctx, one.Plan)
		if err != nil {
			return err
		}
		if isRefused(one.Plan, status) {
			return errs.APIf("the request for %s came back %s", one.Standing.Name(), status)
		}
		answers[one.number] = status
		return nil
	}
	outcomes, stopped, err := changes.CarryOut(numbered, send, write, "roles", limit)
	if err != nil {
		return nil, nil, err
	}
	settled := make([]Outcome, len(outcomes))
	for index, outcome := range outcomes {
		settled[index] = Outcome{Plan: outcome.Plan.Plan, Result: outcome.Result}
		// A request that was sent and now waits for approval is said to wait.
		if outcome.Result == changes.Changed && waitingStatuses[strings.ToLower(answers[outcome.Plan.number])] {
			settled[index].Result = Waiting
		}
	}
	return settled, stopped, nil
}

// isRefused reports whether a request came back as one that will not happen.
func isRefused(planned Plan, status string) bool {
	said := strings.ToLower(status)
	deactivates := slices.ContainsFunc(planned.Changes, func(change changes.Change) bool { return change.After == "eligible" })
	return refusedStatuses[said] && !(deactivates && said == "revoked")
}

// numberedPlan is a plan and its place among the plans carried out.
type numberedPlan struct {
	Plan
	number int
}

// Explained is a request the service refused, with what to do about it when its answer
// says why.
func Explained(refusal *errs.Error) *errs.Error {
	hint := RefusalHint(refusal)
	if hint == "" {
		return refusal
	}
	return &errs.Error{Kind: errs.API, Message: refusal.Message, Status: refusal.Status, Code: refusal.Code,
		RequestID: refusal.RequestID, Hint: hint}
}

// RefusalHint is what to do about a request the service refused, when its answer says why,
// or empty.
func RefusalHint(refusal *errs.Error) string {
	text := strings.ToLower(refusal.Code + " " + refusal.Message)
	for _, known := range refusals {
		if strings.Contains(text, strings.ToLower(known.marker)) {
			return known.hint
		}
	}
	return ""
}

// explain is err as a client's Change returns it: the service's refusal explained, and
// any other error as it is.
func explain(err error) error {
	if found := errs.As(err); found != nil && found.Kind == errs.API {
		return Explained(found)
	}
	return err
}

// activation is the request that activates a role, unless it is active or one is waiting.
func activation(standing Standing, wanted Asked, me string, now time.Time) (Plan, error) {
	if standing.Active != nil {
		return Plan{Standing: standing}, nil
	}
	if standing.Waiting != nil {
		return Plan{Plan: changes.Plan{Problem: Waiting}, Standing: standing}, nil
	}
	if standing.GivenBack {
		return Plan{Plan: changes.Plan{Problem: JustEnded}, Standing: standing}, nil
	}
	settings := standing.Settings
	if settings == nil {
		return Plan{}, errors.New("an activation is planned with the role's settings read")
	}
	span, err := spanOf(standing, wanted, *settings)
	if err != nil {
		return Plan{}, err
	}
	if settings.RequiresTicket && wanted.Ticket == "" {
		return Plan{}, errs.Inputf("%s wants a ticket", standing.Name()).WithHint("give its number with --ticket")
	}
	body, err := activationBody(standing, wanted, me, now, span)
	if err != nil {
		return Plan{}, err
	}
	planned := []changes.Change{
		{Field: "state", Before: "eligible", After: "active"},
		{Field: "duration", Before: nil, After: isoText(span)},
	}
	return Plan{Plan: changes.Plan{Changes: planned}, Standing: standing, Body: body, Notes: notes(standing.Name(), *settings)}, nil
}

// deactivation is the request that deactivates a role, when it is held by having been
// activated.
func deactivation(standing Standing, me string, now time.Time) (Plan, error) {
	active := standing.Active
	switch {
	case active == nil:
		return Plan{Standing: standing}, nil
	case !active.Activated():
		return Plan{Plan: changes.Plan{Problem: AssignedOutright}, Standing: standing}, nil
	case !active.Starts.IsZero() && now.Sub(active.Starts) < settle:
		return Plan{Plan: changes.Plan{Problem: TooSoon}, Standing: standing}, nil
	}
	body, err := deactivationBody(standing, me)
	if err != nil {
		return Plan{}, err
	}
	planned := []changes.Change{{Field: "state", Before: "active", After: "eligible"}}
	return Plan{Plan: changes.Plan{Changes: planned}, Standing: standing, Body: body}, nil
}

// spanOf is how long the activation lasts: what was asked, within the longest the role
// allows, else that longest.
func spanOf(standing Standing, wanted Asked, settings Settings) (time.Duration, error) {
	longest, said := iso(settings.MaxActivation)
	if wanted.Duration == nil {
		if !said {
			return 0, errs.Inputf("the settings of %s do not say how long it may be active", standing.Name()).
				WithHint("say how long with --for")
		}
		return longest, nil
	}
	if said && *wanted.Duration > longest {
		return 0, errs.Inputf("%s can be active for %s at most", standing.Name(), util.FormatSpan(longest)).
			WithHint("give that or less with --for, or leave --for out for the longest")
	}
	return *wanted.Duration, nil
}

// notes are what activating the role takes that cannot be checked from here.
func notes(role string, settings Settings) []string {
	var found []string
	if settings.RequiresApproval {
		by := ""
		if len(settings.Approvers) > 0 {
			by = " by " + strings.Join(settings.Approvers, ", ")
		}
		found = append(found, fmt.Sprintf("%s needs approval%s: the request waits for it", role, by))
	}
	if settings.RequiresMFA {
		found = append(found, role+" needs MFA: if the request is refused, sign in again with MFA")
	}
	if settings.AuthenticationContext != "" {
		found = append(found, fmt.Sprintf("%s asks for the authentication context %s, which cannot be given from here: "+
			"if the request is refused, activate it in the portal", role, settings.AuthenticationContext))
	}
	return found
}

// activationBody is what an area's API is sent to activate a role.
func activationBody(standing Standing, wanted Asked, me string, now time.Time, span time.Duration) (map[string]any, error) {
	switch standing.Area {
	case "entra":
		return entraActivation(standing, wanted, me, now, span), nil
	case "groups":
		return groupActivation(standing, wanted, me, now, span), nil
	case "azure":
		return azureActivation(standing, wanted, me, now, span)
	}
	return nil, fmt.Errorf("no PIM area is named %q", standing.Area)
}

// deactivationBody is what an area's API is sent to deactivate a role.
func deactivationBody(standing Standing, me string) (map[string]any, error) {
	switch standing.Area {
	case "entra":
		return map[string]any{"action": "selfDeactivate", "principalId": me, "roleDefinitionId": standing.RoleID,
			"directoryScopeId": standing.Place}, nil
	case "groups":
		return map[string]any{"accessId": standing.RoleID, "principalId": me, "groupId": standing.Place,
			"action": "selfDeactivate"}, nil
	case "azure":
		eligibility, err := eligibilityOf(standing)
		if err != nil {
			return nil, err
		}
		return map[string]any{"properties": map[string]any{"principalId": me, "roleDefinitionId": standing.RoleID,
			"requestType": "SelfDeactivate", "linkedRoleEligibilityScheduleId": eligibility}}, nil
	}
	return nil, fmt.Errorf("no PIM area is named %q", standing.Area)
}

func entraActivation(standing Standing, wanted Asked, me string, now time.Time, span time.Duration) map[string]any {
	body := map[string]any{
		"action": "selfActivate", "principalId": me, "roleDefinitionId": standing.RoleID,
		"directoryScopeId": standing.Place, "justification": wanted.Reason,
		// The reference's own example writes AfterDuration for an Entra role, and
		// afterDuration for a group.
		"scheduleInfo": schedule(now, span, "AfterDuration"),
	}
	addTicket(body, wanted)
	return body
}

func groupActivation(standing Standing, wanted Asked, me string, now time.Time, span time.Duration) map[string]any {
	body := map[string]any{
		"accessId": standing.RoleID, "principalId": me, "groupId": standing.Place, "action": "selfActivate",
		"justification": wanted.Reason, "scheduleInfo": schedule(now, span, "afterDuration"),
	}
	addTicket(body, wanted)
	return body
}

func azureActivation(standing Standing, wanted Asked, me string, now time.Time, span time.Duration) (map[string]any, error) {
	eligibility, err := eligibilityOf(standing)
	if err != nil {
		return nil, err
	}
	properties := map[string]any{
		"principalId": me, "roleDefinitionId": standing.RoleID, "requestType": "SelfActivate",
		"linkedRoleEligibilityScheduleId": eligibility, "justification": wanted.Reason,
		"scheduleInfo": schedule(now, span, "AfterDuration"),
	}
	addTicket(properties, wanted)
	// An eligibility given with a condition is activated with it, as the reference's
	// example is.
	if standing.Eligible != nil {
		if condition := arm(standing.Eligible.Raw, "condition"); condition != "" {
			properties["condition"] = condition
			properties["conditionVersion"] = arm(standing.Eligible.Raw, "conditionVersion")
		}
	}
	return map[string]any{"properties": properties}, nil
}

// eligibilityOf is the name of the eligibility an Azure role comes from, which its
// request links itself to: from the eligible role, else from the active one that came of
// it.
func eligibilityOf(standing Standing) (string, error) {
	found := ""
	if standing.Eligible != nil {
		found = arm(standing.Eligible.Raw, "roleEligibilityScheduleId")
	}
	if found == "" && standing.Active != nil {
		found = arm(standing.Active.Raw, "linkedRoleEligibilityScheduleId")
	}
	name := found
	if !util.IsGUID(found) {
		if parsed, ok := microsoft.TryParseResourceID(found); ok {
			name = parsed.Name()
		}
	}
	if !util.IsGUID(name) {
		return "", errs.APIf("Azure PIM did not say which eligibility %s comes from", standing.Role)
	}
	return strings.ToLower(util.PythonStrip(name)), nil
}

// schedule is from now, for span: every example in the reference gives the start.
func schedule(now time.Time, span time.Duration, kind string) map[string]any {
	return map[string]any{
		"startDateTime": now.UTC().Format("2006-01-02T15:04:05Z"),
		"expiration":    map[string]any{"type": kind, "duration": isoText(span)},
	}
}

// addTicket gives body the ticket an activation is under, when it has one.
func addTicket(body map[string]any, wanted Asked) {
	if wanted.Ticket == "" {
		return
	}
	info := map[string]any{"ticketNumber": wanted.Ticket}
	if wanted.TicketSystem != "" {
		info["ticketSystem"] = wanted.TicketSystem
	}
	body["ticketInfo"] = info
}

// iso is an ISO 8601 duration of days, hours, minutes and seconds (PT8H, P1D); said is
// false when text is not one, or is longer than a time.Duration holds.
func iso(text string) (span time.Duration, said bool) {
	match := isoSpan.FindStringSubmatch(util.PythonStrip(text))
	if match == nil {
		return 0, false
	}
	for index, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second} {
		part := match[index+1]
		if part == "" {
			continue
		}
		said = true
		number, err := strconv.ParseInt(part, 10, 64)
		if err != nil || number > int64((maxSpan-span)/unit) {
			return 0, false
		}
		span += time.Duration(number) * unit
	}
	return span, said
}

// isoText is whole minutes as ISO 8601, in hours and minutes as the reference writes
// them: PT8H, PT30M, PT1H30M.
func isoText(span time.Duration) string {
	minutes := int64(span / time.Minute)
	text := "PT"
	if hours := minutes / 60; hours != 0 {
		text += strconv.FormatInt(hours, 10) + "H"
	}
	if rest := minutes % 60; rest != 0 {
		text += strconv.FormatInt(rest, 10) + "M"
	}
	return text
}

// line is value trimmed, when it is one line of text.
func line(value, what string) (string, error) {
	text := util.PythonStrip(value)
	if control.MatchString(text) {
		return "", errs.Inputf("%s is one line of text", what)
	}
	return text, nil
}

// isDigits reports whether text is a number with no unit: digits, and at least one.
func isDigits(text string) bool {
	for _, char := range text {
		if !unicode.IsDigit(char) {
			return false
		}
	}
	return text != ""
}
