package pim

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// PIM for Entra roles and for groups, through Microsoft Graph v1.0.
//
// "Mine" views use Graph's filterByCurrentUser, so they need a delegated token (the Azure
// CLI's does not carry the scopes; a profile with auth = "interactive" or "device-code"
// does). A named principal is asked with a principalId filter, which an app
// registration's application permissions can serve. Graph asks for a ReadWrite scope
// even to list requests. Everything here reads but Change, which sends the one request
// that activates or deactivates a role of the signed-in user's own.

const (
	rolesPath  = "/v1.0/roleManagement/directory"
	groupsPath = "/v1.0/identityGovernance/privilegedAccess/group"
)

// GraphClient is PIM for Entra roles and PIM for Groups.
type GraphClient struct {
	API       *httpx.Client
	mu        sync.Mutex
	roleNames map[string]string
	// roleOrder is the role definitions' ids as Graph listed them, so a name two roles
	// share is always the first of them.
	roleOrder  []string
	groupNames map[string]string
}

// NewGraph is a Graph PIM client for api's tenant.
func NewGraph(api microsoft.API) (*GraphClient, error) {
	client, err := api.Graph("Graph PIM")
	if err != nil {
		return nil, err
	}
	return &GraphClient{API: client, groupNames: map[string]string{}}, nil
}

// RoleEligible is the Entra roles the signed-in user (or principalID) may activate.
func (c *GraphClient) RoleEligible(ctx context.Context, principalID string) ([]Assignment, error) {
	items, err := c.mineOrTheirs(ctx, rolesPath+"/roleEligibilityScheduleInstances", principalID, "principal")
	if err != nil {
		return nil, err
	}
	return c.roleAssignments(ctx, items, "eligible")
}

// RoleActive is the Entra roles the signed-in user (or principalID) holds now.
func (c *GraphClient) RoleActive(ctx context.Context, principalID string) ([]Assignment, error) {
	items, err := c.mineOrTheirs(ctx, rolesPath+"/roleAssignmentScheduleInstances", principalID, "principal")
	if err != nil {
		return nil, err
	}
	return c.roleAssignments(ctx, items, "active")
}

// RoleRequests is the role requests the signed-in user (or principalID) made, or with
// approver those waiting on them; the newest first.
func (c *GraphClient) RoleRequests(ctx context.Context, approver bool, principalID string) ([]Request, error) {
	items, err := c.mineOrTheirs(ctx, rolesPath+"/roleAssignmentScheduleRequests", principalID, on(approver))
	if err != nil {
		return nil, err
	}
	names, err := c.RoleNames(ctx)
	if err != nil {
		return nil, err
	}
	var found []Request
	for _, item := range items {
		found = append(found, graphRequest("entra", item, names))
	}
	return newest(found), nil
}

func on(approver bool) string {
	if approver {
		return "approver"
	}
	return "principal"
}

// RoleSettings is an Entra role's PIM settings, for the whole directory.
func (c *GraphClient) RoleSettings(ctx context.Context, role string) (Settings, error) {
	roleID, err := c.roleID(ctx, role)
	if err != nil {
		return Settings{}, err
	}
	assignments, err := httpx.Collect(c.API.All(ctx, "/v1.0/policies/roleManagementPolicyAssignments", url.Values{
		"$filter": {"scopeId eq '/' and scopeType eq 'DirectoryRole' and roleDefinitionId eq " + util.ODataString(roleID)},
		"$expand": {"policy($expand=rules)"}}, ""))
	if err != nil {
		return Settings{}, err
	}
	if len(assignments) == 0 {
		return Settings{}, errs.NotFoundf("no PIM settings for the Entra role '%s'", role)
	}
	names, _ := c.RoleNames(ctx)
	name := names[roleID]
	if name == "" {
		name = role
	}
	return SettingsFromRules("entra", name, "/", fields.Objects(fields.Map(assignments[0]["policy"])["rules"])), nil
}

// RoleNames is every directory role definition's name by id, fetched once.
func (c *GraphClient) RoleNames(ctx context.Context) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.roleNames != nil {
		return c.roleNames, nil
	}
	items, err := httpx.Collect(c.API.All(ctx, rolesPath+"/roleDefinitions", url.Values{"$select": {"id,displayName"}}, ""))
	if err != nil {
		return nil, err
	}
	c.roleNames = map[string]string{}
	for _, item := range items {
		id := fields.Text(item, "id")
		if _, listed := c.roleNames[id]; !listed {
			c.roleOrder = append(c.roleOrder, id)
		}
		c.roleNames[id] = fields.Text(item, "displayName")
	}
	return c.roleNames, nil
}

// GroupEligible is the group memberships and ownerships the signed-in user (or
// principalID) could activate.
func (c *GraphClient) GroupEligible(ctx context.Context, principalID string) ([]Assignment, error) {
	items, err := c.mineOrTheirs(ctx, groupsPath+"/eligibilityScheduleInstances", principalID, "principal")
	if err != nil {
		return nil, err
	}
	return c.groupAssignments(ctx, items, "eligible"), nil
}

// GroupActive is the group memberships and ownerships the signed-in user (or principalID)
// holds now.
func (c *GraphClient) GroupActive(ctx context.Context, principalID string) ([]Assignment, error) {
	items, err := c.mineOrTheirs(ctx, groupsPath+"/assignmentScheduleInstances", principalID, "principal")
	if err != nil {
		return nil, err
	}
	return c.groupAssignments(ctx, items, "active"), nil
}

// GroupRequests is the group requests the signed-in user (or principalID) made, or with
// approver those waiting on them; the newest first.
func (c *GraphClient) GroupRequests(ctx context.Context, approver bool, principalID string) ([]Request, error) {
	items, err := c.mineOrTheirs(ctx, groupsPath+"/assignmentScheduleRequests", principalID, on(approver))
	if err != nil {
		return nil, err
	}
	var found []Request
	for _, item := range items {
		request := graphRequest("groups", item, nil)
		request.Role = fields.Text(item, "accessId")
		request.Scope = c.GroupName(ctx, fields.Text(item, "groupId"))
		found = append(found, request)
	}
	return newest(found), nil
}

// GroupSettings is a group's PIM settings for its members (member) or owners (owner).
func (c *GraphClient) GroupSettings(ctx context.Context, groupID, access string) (Settings, error) {
	id, err := util.RequireGUID(groupID, "an object id")
	if err != nil {
		return Settings{}, err
	}
	assignments, err := httpx.Collect(c.API.All(ctx, "/v1.0/policies/roleManagementPolicyAssignments", url.Values{
		"$filter": {"scopeId eq " + util.ODataString(id) + " and scopeType eq 'Group' and roleDefinitionId eq " + util.ODataString(access)},
		"$expand": {"policy($expand=rules)"}}, ""))
	if err != nil {
		return Settings{}, err
	}
	if len(assignments) == 0 {
		return Settings{}, errs.NotFoundf("no PIM settings for group %s (%s)", id, access)
	}
	return SettingsFromRules("groups", access, c.GroupName(ctx, id), fields.Objects(fields.Map(assignments[0]["policy"])["rules"])), nil
}

// GroupName is a group's display name, cached; its id when the name cannot be read.
func (c *GraphClient) GroupName(ctx context.Context, groupID string) string {
	if !util.IsGUID(groupID) {
		// Never build a path from something that is not an object id.
		return groupID
	}
	c.mu.Lock()
	name, known := c.groupNames[groupID]
	c.mu.Unlock()
	if known {
		return name
	}
	name = groupID
	if data, err := c.API.Get(ctx, "/v1.0/groups/"+groupID, url.Values{"$select": {"displayName"}}); err == nil && fields.Text(data, "displayName") != "" {
		name = fields.Text(data, "displayName")
	}
	c.mu.Lock()
	c.groupNames[groupID] = name
	c.mu.Unlock()
	return name
}

// Activating and deactivating.

// RoleStandings is where each of roles (Entra roles, by name or id) stands for the
// signed-in user, in the order given, a role named twice given once.
//
// Their eligible and active roles are read once for all of them. With activating their
// requests are read too, to find one that is waiting, and the settings of each role that
// an activation would be planned for. directoryScope says where, for a role that is
// theirs at more than one directory scope, and is nil when none was named.
func (c *GraphClient) RoleStandings(ctx context.Context, roles []string, directoryScope *string, activating bool) ([]Standing, error) {
	var listed Listed
	var err error
	if listed.Eligible, err = c.RoleEligible(ctx, ""); err != nil {
		return nil, err
	}
	if listed.Active, err = c.RoleActive(ctx, ""); err != nil {
		return nil, err
	}
	if activating {
		if listed.Requests, err = c.RoleRequests(ctx, false, ""); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	var found []Standing
	for _, role := range roles {
		one, err := c.roleStanding(ctx, role, listed, directoryScope)
		if err != nil {
			return nil, err
		}
		key := one.RoleID + "\x00" + strings.ToLower(one.Place)
		if seen[key] {
			continue
		}
		if activating && NeedsSettings(one) {
			settings, err := c.RoleSettings(ctx, one.RoleID)
			if err != nil {
				return nil, err
			}
			one.Settings = &settings
		}
		seen[key] = true
		found = append(found, one)
	}
	return found, nil
}

// roleStanding is where one role, by name or id, stands among what was listed.
func (c *GraphClient) roleStanding(ctx context.Context, role string, listed Listed, directoryScope *string) (Standing, error) {
	roleID, err := c.roleID(ctx, role)
	if err != nil {
		return Standing{}, err
	}
	names, err := c.RoleNames(ctx)
	if err != nil {
		return Standing{}, err
	}
	name, known := names[roleID]
	if !known {
		name = util.PythonStrip(role)
	}
	return EntraStanding(roleID, name, listed, directoryScope)
}

// GroupStandings is where being a member or an owner (access) of each of groups (by name
// or object id) stands for the signed-in user, in the order given, a group named twice
// given once. What is read is as for RoleStandings.
func (c *GraphClient) GroupStandings(ctx context.Context, groups []string, access string, activating bool) ([]Standing, error) {
	if access != "member" && access != "owner" {
		return nil, errors.New("access is member or owner")
	}
	var listed Listed
	var err error
	if listed.Eligible, err = c.GroupEligible(ctx, ""); err != nil {
		return nil, err
	}
	if listed.Active, err = c.GroupActive(ctx, ""); err != nil {
		return nil, err
	}
	if activating {
		if listed.Requests, err = c.GroupRequests(ctx, false, ""); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	var found []Standing
	for _, group := range groups {
		one, err := GroupStanding(util.PythonStrip(group), access, listed)
		if err != nil {
			return nil, err
		}
		if seen[one.Place] {
			continue
		}
		if activating && NeedsSettings(one) {
			settings, err := c.GroupSettings(ctx, one.Place, access)
			if err != nil {
				return nil, err
			}
			one.Settings = &settings
		}
		seen[one.Place] = true
		found = append(found, one)
	}
	return found, nil
}

// Change sends the request planned holds (see PlanChange) for an Entra role or a group,
// and gives the status it came back with: Provisioned or Granted for one that took
// effect, PendingApproval for one that waits. It is sent once: after a timeout it is not
// sent again, in case it was taken.
func (c *GraphClient) Change(ctx context.Context, planned Plan) (string, error) {
	if planned.Standing.Area == "azure" {
		return "", errors.New("an Azure role's request goes through Resource Manager")
	}
	collection := rolesPath + "/roleAssignmentScheduleRequests"
	if planned.Standing.Area == "groups" {
		collection = groupsPath + "/assignmentScheduleRequests"
	}
	answer, err := c.API.Do(ctx, http.MethodPost, collection, httpx.Call{JSON: requestBody(planned), AllowEmpty: true, Once: true})
	if err != nil {
		return "", explain(err)
	}
	return fields.Text(answer, "status"), nil
}

// requestBody is the body a plan's request is sent with: an object, even when the plan
// holds none.
func requestBody(planned Plan) map[string]any {
	if planned.Body == nil {
		return map[string]any{}
	}
	return planned.Body
}

// listedRoles is the role definitions' ids, in the order Graph listed them.
func (c *GraphClient) listedRoles() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.roleOrder
}

func (c *GraphClient) mineOrTheirs(ctx context.Context, path, principalID, side string) ([]fields.Object, error) {
	if principalID != "" {
		id, err := util.RequireGUID(principalID, "an object id")
		if err != nil {
			return nil, err
		}
		return httpx.Collect(c.API.All(ctx, path, url.Values{"$filter": {"principalId eq " + util.ODataString(id)}}, ""))
	}
	return httpx.Collect(c.API.All(ctx, path+"/filterByCurrentUser(on="+util.ODataString(side)+")", nil, ""))
}

func (c *GraphClient) roleID(ctx context.Context, role string) (string, error) {
	if util.IsGUID(role) {
		return strings.ToLower(strings.TrimSpace(role)), nil
	}
	names, err := c.RoleNames(ctx)
	if err != nil {
		return "", err
	}
	for _, id := range c.listedRoles() {
		if strings.EqualFold(names[id], strings.TrimSpace(role)) {
			return id, nil
		}
	}
	return "", errs.NotFoundf("no Entra role is named '%s'", role)
}

func (c *GraphClient) roleAssignments(ctx context.Context, items []fields.Object, state string) ([]Assignment, error) {
	names, err := c.RoleNames(ctx)
	if err != nil {
		return nil, err
	}
	var found []Assignment
	for _, item := range items {
		roleID := fields.Text(item, "roleDefinitionId")
		found = append(found, Assignment{Area: "entra", State: state, Role: first(names[roleID], roleID),
			Scope: first(fields.Text(item, "directoryScopeId"), "/"), PrincipalID: fields.Text(item, "principalId"),
			MemberType: fields.Text(item, "memberType"), AssignmentType: fields.Text(item, "assignmentType"),
			Starts: fields.When(item, "startDateTime"), Ends: fields.When(item, "endDateTime"), Raw: item})
	}
	sort.SliceStable(found, func(a, b int) bool { return strings.ToLower(found[a].Role) < strings.ToLower(found[b].Role) })
	return found, nil
}

func (c *GraphClient) groupAssignments(ctx context.Context, items []fields.Object, state string) []Assignment {
	var found []Assignment
	for _, item := range items {
		found = append(found, Assignment{Area: "groups", State: state, Role: fields.Text(item, "accessId"),
			Scope: c.GroupName(ctx, fields.Text(item, "groupId")), PrincipalID: fields.Text(item, "principalId"),
			MemberType: fields.Text(item, "memberType"), AssignmentType: fields.Text(item, "assignmentType"),
			Starts: fields.When(item, "startDateTime"), Ends: fields.When(item, "endDateTime"), Raw: item})
	}
	sort.SliceStable(found, func(a, b int) bool {
		scopeA, scopeB := strings.ToLower(found[a].Scope), strings.ToLower(found[b].Scope)
		if scopeA != scopeB {
			return scopeA < scopeB
		}
		return found[a].Role < found[b].Role
	})
	return found
}

func graphRequest(area string, item fields.Object, roleNames map[string]string) Request {
	schedule := fields.Map(item["scheduleInfo"])
	expiration := fields.Map(schedule["expiration"])
	roleID := fields.Text(item, "roleDefinitionId")
	return Request{
		Area: area, ID: fields.Text(item, "id"), Action: fields.Text(item, "action"), Status: fields.Text(item, "status"),
		Role: first(roleNames[roleID], roleID), Scope: first(fields.Text(item, "directoryScopeId"), "/"),
		PrincipalID: fields.Text(item, "principalId"), Justification: fields.Text(item, "justification"),
		Created: fields.When(item, "createdDateTime"), Starts: fields.When(schedule, "startDateTime"),
		Ends: fields.When(expiration, "endDateTime"), Duration: fields.Text(expiration, "duration"),
		Ticket: fields.Text(fields.Map(item["ticketInfo"]), "ticketNumber"), Raw: item,
	}
}
