package pim

import (
	"slices"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// A role as it stands for whoever is signed in: whether they can activate it, hold it
// now, or have asked for it and are waiting.
//
// Each of the three areas names a role its own way: an Entra role by its definition and a
// directory scope, an Azure role by its definition and a resource scope, a group by its id
// and member or owner. Each function here takes what the area's API listed for the person
// (their eligible roles, their active ones and their requests) and picks one role out of
// them. Nothing here asks an API anything.

// hintNames is how many scopes or groups a hint names before it stops.
const hintNames = 10

// sameMoment is how far apart Resource Manager may put the start of an activation and of
// the role it gave.
const sameMoment = 2 * time.Second

// Standing is one role, as it stands for whoever is signed in.
//
// Role and Scope are as a person is shown them. RoleID and Place are as the API has them:
// a role definition's id and a directory or resource scope, or for a group member or owner
// and the group's id. Eligible is set when the role can be activated, Active when it is
// held now, Waiting when an activation has been asked for and not yet approved. GivenBack is
// set for an Azure role deactivated so recently that Azure will not activate it again yet.
// Settings is what activating it takes, read only when an activation is being planned.
type Standing struct {
	Area      string
	Role      string
	Scope     string
	RoleID    string
	Place     string
	Eligible  *Assignment
	Active    *Assignment
	Waiting   *Request
	GivenBack bool
	Settings  *Settings
}

// Name is what to call it in a sentence: the role, or for a group "member of" or "owner
// of" the group, since member alone does not say which.
func (s Standing) Name() string {
	if s.Area == "groups" {
		return s.Role + " of " + s.Scope
	}
	return s.Role
}

// NeedsSettings reports whether an activation would be planned for a role as it stands,
// and so what its settings ask is worth reading: it can be activated now, and neither is
// nor waits to be.
func NeedsSettings(standing Standing) bool {
	return standing.Eligible != nil && standing.Active == nil && standing.Waiting == nil && !standing.GivenBack
}

// Listed is what an area's API listed for whoever is signed in: the roles they can
// activate, the ones they hold now, and their requests (none, when only deactivating).
type Listed struct {
	Eligible []Assignment
	Active   []Assignment
	Requests []Request
}

// roles are the eligible roles, then the active ones.
func (l Listed) roles() []Assignment {
	found := make([]Assignment, 0, len(l.Eligible)+len(l.Active))
	found = append(found, l.Eligible...)
	return append(found, l.Active...)
}

// EntraStanding is where the Entra role roleID (shown as name) stands, among the
// signed-in user's eligible roles, active roles and requests.
//
// A role can be theirs at more than one directory scope (the whole directory and an
// administrative unit, say): directoryScope says which, and is nil when none was named. A
// NotFound error when the role is not theirs to activate or deactivate, an Ambiguous one
// when it is theirs at several scopes and none was named.
func EntraStanding(roleID, name string, listed Listed, directoryScope *string) (Standing, error) {
	var mine []Assignment
	for _, item := range listed.roles() {
		if same(entraRole(item), roleID) {
			mine = append(mine, item)
		}
	}
	place, err := directory(mine, name, directoryScope)
	if err != nil {
		return Standing{}, err
	}
	var here []Assignment
	for _, item := range mine {
		if same(directoryScopeOf(item.Raw), place) {
			here = append(here, item)
		}
	}
	isThis := func(request Request) bool {
		return same(fields.Text(request.Raw, "roleDefinitionId"), roleID) && same(directoryScopeOf(request.Raw), place)
	}
	return Standing{
		Area: "entra", Role: name, Scope: place, RoleID: roleID, Place: place,
		Eligible: firstIn(here, "eligible"), Active: held(here), Waiting: waiting(listed.Requests, isThis),
	}, nil
}

// GroupStanding is where being a member or an owner (access) of group stands, among the
// signed-in user's eligible memberships, active ones and requests.
//
// group is the group's object id, or its name as those lists show it. A NotFound error
// when it is not theirs to activate or deactivate, an Ambiguous one when several of their
// groups share the name.
func GroupStanding(group, access string, listed Listed) (Standing, error) {
	byID := util.IsGUID(group)
	var mine []Assignment
	var groupIDs []string
	for _, item := range listed.roles() {
		shown := item.Scope
		if byID {
			shown = groupID(item)
		}
		if item.Role == access && same(shown, group) {
			mine = append(mine, item)
			groupIDs = append(groupIDs, groupID(item))
		}
	}
	ids := distinct(groupIDs)
	if len(ids) == 0 {
		return Standing{}, errs.NotFoundf("you are not %s of a group %s through PIM, nor can be", article(access), util.PythonRepr(group)).
			WithHint("list the groups you can activate with the eligible command, and give a group's object id if its name " +
				"is not shown there; ownership is asked for with --owner")
	}
	if len(ids) > 1 {
		return Standing{}, errs.Ambiguousf("%d of your groups are named %s", len(ids), util.PythonRepr(group)).
			WithHint("give the group's object id: %s", some(ids))
	}
	id := ids[0]
	isThis := func(request Request) bool {
		return same(fields.Text(request.Raw, "groupId"), id) && fields.Text(request.Raw, "accessId") == access
	}
	return Standing{
		Area: "groups", Role: access, Scope: mine[0].Scope, RoleID: access, Place: id,
		Eligible: firstIn(mine, "eligible"), Active: held(mine), Waiting: waiting(listed.Requests, isThis),
	}, nil
}

// AzureStanding is where the Azure role named role stands at scope (a resource scope's
// id), among the signed-in user's eligible roles, active roles and requests.
//
// The role is looked for at exactly that scope: one given at a management group is
// activated there, not at a subscription below it. A NotFound error when it is not theirs
// there, saying where it is. A role they have just given back is not held, whatever
// listed.Active says of it (see outrightAt).
func AzureStanding(role, scope string, listed Listed) (Standing, error) {
	var named, here []Assignment
	for _, item := range listed.roles() {
		if !same(item.Role, role) {
			continue
		}
		named = append(named, item)
		if same(arm(item.Raw, "scope"), scope) {
			here = append(here, item)
		}
	}
	if len(here) == 0 {
		var scopes []string
		for _, item := range named {
			scopes = append(scopes, arm(item.Raw, "scope"))
		}
		return Standing{}, errs.NotFoundf("you neither hold nor can activate %s at %s", role, scope).
			WithHint("%s", whereItIs(distinct(scopes)))
	}
	wanted := definition(here[0].Raw)
	var sameRole []Assignment
	for _, item := range here {
		if same(definition(item.Raw), wanted) {
			sameRole = append(sameRole, item)
		}
	}
	isThis := func(request Request) bool {
		return same(definition(request.Raw), wanted) && same(arm(request.Raw, "scope"), scope)
	}
	var own []Request
	for _, request := range listed.Requests {
		if isThis(request) {
			own = append(own, request)
		}
	}
	listedAs := len(sameRole)
	sameRole = slices.DeleteFunc(sameRole, func(item Assignment) bool { return givenBack(item, own) })
	left, active := len(sameRole) < listedAs, held(sameRole)
	return Standing{
		Area: "azure", Role: here[0].Role, Scope: here[0].Scope,
		RoleID: arm(here[0].Raw, "roleDefinitionId"), Place: arm(here[0].Raw, "scope"),
		Eligible: firstIn(sameRole, "eligible"), Active: active, Waiting: waiting(own, isThis),
		GivenBack: left && active == nil,
	}, nil
}

// outrightAt reports whether an Azure role is listed at scope as assigned outright.
//
// For some minutes after a role is deactivated Resource Manager lists it that way, with no
// end, though the role assignment behind it has gone, and refuses to activate it again
// (RoleAssignmentExists). The person's own requests tell the two apart, so they are worth
// reading when this is true.
func outrightAt(active []Assignment, scope string) bool {
	return slices.ContainsFunc(active, func(item Assignment) bool {
		return !item.Activated() && same(arm(item.Raw, "scope"), scope)
	})
}

// givenBack reports whether an Azure role listed as assigned outright was in fact
// activated, and has been deactivated since: it began with an activation of theirs, which a
// role that was assigned did not. requests are the person's own for that role at that scope.
func givenBack(item Assignment, requests []Request) bool {
	if item.State != "active" || item.Activated() || item.Starts.IsZero() {
		return false
	}
	began, ended := false, false
	for _, request := range requests {
		switch strings.ToLower(request.Action) {
		case "selfactivate":
			began = began || !request.Starts.IsZero() && request.Starts.Sub(item.Starts).Abs() <= sameMoment
		case "selfdeactivate":
			done := strings.EqualFold(request.Status, "revoked") || strings.EqualFold(request.Status, "provisioned")
			ended = ended || done && request.Created.After(item.Starts)
		}
	}
	return began && ended
}

// directory is the one directory scope a role is meant at: the one asked for, else the
// only one.
func directory(mine []Assignment, name string, asked *string) (string, error) {
	var scopes []string
	for _, item := range mine {
		scopes = append(scopes, directoryScopeOf(item.Raw))
	}
	places := distinct(scopes)
	if asked != nil {
		for _, place := range places {
			if same(place, *asked) {
				return place, nil
			}
		}
		return "", errs.NotFoundf("you neither hold nor can activate %s at %s", name, util.PythonStrip(*asked)).
			WithHint("%s", whereItIs(places))
	}
	if len(places) == 0 {
		return "", errs.NotFoundf("you neither hold nor can activate the Entra role %s", name).
			WithHint("list the roles you can activate with the eligible command")
	}
	if len(places) > 1 {
		return "", errs.Ambiguousf("%s is yours at %d directory scopes", name, len(places)).
			WithHint("say which with --directory-scope: %s", some(places))
	}
	return places[0], nil
}

// whereItIs is the hint for a role that is not the person's where they said: where it is
// theirs, or how to find out when it is theirs nowhere.
func whereItIs(places []string) string {
	if len(places) == 0 {
		return "list the roles you can activate with the eligible command"
	}
	return "it is yours at: " + some(places)
}

// firstIn is the first of items in state (eligible or active), or nil.
func firstIn(items []Assignment, state string) *Assignment {
	for _, item := range items {
		if item.State == state {
			return &item
		}
	}
	return nil
}

// held is how a role is held now: by having been activated, when it is held that way at
// all, since that is the one that can be deactivated.
func held(items []Assignment) *Assignment {
	var outright *Assignment
	for _, item := range items {
		if item.State != "active" {
			continue
		}
		if item.Activated() {
			return &item
		}
		if outright == nil {
			outright = &item
		}
	}
	return outright
}

// waiting is the person's own request to activate this role that is still waiting for
// approval, or nil.
func waiting(requests []Request, isThis func(Request) bool) *Request {
	for _, request := range requests {
		if strings.EqualFold(request.Action, "selfactivate") && request.Pending() && isThis(request) {
			return &request
		}
	}
	return nil
}

func entraRole(item Assignment) string { return fields.Text(item.Raw, "roleDefinitionId") }

// directoryScopeOf is the directory scope a Graph record is at: the whole directory when
// it names none.
func directoryScopeOf(raw fields.Object) string {
	return first(fields.Text(raw, "directoryScopeId"), "/")
}

func groupID(item Assignment) string { return fields.Text(item.Raw, "groupId") }

// arm is one of a Resource Manager record's own properties.
func arm(raw fields.Object, key string) string {
	return fields.Text(fields.Map(raw["properties"]), key)
}

// definition is the name of the role definition a Resource Manager record is for. The one
// role's id is written under whichever scope it was read at, so it is the name that says
// two records are for one role.
func definition(raw fields.Object) string {
	whole := arm(raw, "roleDefinitionId")
	if parsed, ok := microsoft.TryParseResourceID(whole); ok {
		return parsed.Name()
	}
	return whole
}

// same reports whether two ids or names are one, whatever the case of their letters.
func same(first, second string) bool {
	return strings.EqualFold(util.PythonStrip(first), util.PythonStrip(second))
}

// distinct is each value once, in the order met, whatever the case of its letters.
func distinct(values []string) []string {
	seen := map[string]bool{}
	var found []string
	for _, value := range values {
		folded := strings.ToLower(value)
		if value == "" || seen[folded] {
			continue
		}
		seen[folded] = true
		found = append(found, value)
	}
	return found
}

// some is the first few of values, for a hint.
func some(values []string) string {
	if len(values) > hintNames {
		return strings.Join(values[:hintNames], ", ") + ", ..."
	}
	return strings.Join(values, ", ")
}

func article(access string) string {
	if access == "owner" {
		return "an owner"
	}
	return "a member"
}
