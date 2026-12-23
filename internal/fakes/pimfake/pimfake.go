// Package pimfake is a tenant's Privileged Identity Management as whoever is signed in
// sees it, for the commands that activate and deactivate a role: it answers what they
// read from Graph and Resource Manager, and records what it is sent.
package pimfake

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/armfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

// Who is signed in, the roles and groups the tenant has, and where they are.
const (
	Me            = "88888888-8888-8888-8888-888888888888"
	Reader        = "f2ef992c-3afb-46b9-b7cf-a126ee74c451"
	SecurityAdmin = "194ae4cb-b126-40b2-bd5b-6091b380977d"
	Group         = "55555555-5555-5555-5555-555555555555"
	OtherGroup    = "66666666-6666-6666-6666-666666666666"
	Unit          = "/administrativeUnits/99999999-9999-9999-9999-999999999999"
	Scope         = "/subscriptions/" + armfake.Subscription
	OtherScope    = "/subscriptions/44444444-4444-4444-4444-444444444444"
	Owner         = Scope + "/providers/Microsoft.Authorization/roleDefinitions/8e3af657-a8ff-443c-a75c-2fe8c4bcb635"
	Eligibility   = "b1477448-2cc6-4ceb-93b4-54a202a89413"
)

// Where a request that changes an Entra role, or a group, is posted.
const (
	RolesRequests  = "/v1.0/roleManagement/directory/roleAssignmentScheduleRequests"
	GroupsRequests = "/v1.0/identityGovernance/privilegedAccess/group/assignmentScheduleRequests"
)

const (
	armHost       = "management.azure.com"
	rolesPath     = "/v1.0/roleManagement/directory/"
	groupsPath    = "/v1.0/identityGovernance/privilegedAccess/group/"
	authorization = "/providers/Microsoft.Authorization/"
	policiesPath  = "/v1.0/policies/roleManagementPolicyAssignments"
	mine          = "/filterByCurrentUser(on='principal')"
)

// Now is the time the tests of these commands run at.
var Now = time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)

// roleNames are the Entra role definitions, in the order Graph lists them.
var roleNames = [][2]string{{Reader, "Global Reader"}, {SecurityAdmin, "Security Administrator"}}

// groupNames are the groups: two share a name.
var groupNames = map[string]string{Group: "Platform Admins", OtherGroup: "Platform Admins"}

// Fields are fields set on a record, over the ones its builder gives it.
type Fields = map[string]any

// Rules are a role's settings in full: eight hours, MFA and a justification, approval by
// Security Leads, an authentication context, and how long assignments may last.
func Rules() []any {
	return []any{
		Fields{"id": "Expiration_EndUser_Assignment", "isExpirationRequired": true, "maximumDuration": "PT8H"},
		Fields{"id": "Enablement_EndUser_Assignment", "enabledRules": []any{"MultiFactorAuthentication", "Justification"}},
		Fields{"id": "Approval_EndUser_Assignment", "setting": Fields{"isApprovalRequired": true,
			"approvalStages": []any{Fields{"primaryApprovers": []any{Fields{"description": "Security Leads"}}}}}},
		Fields{"id": "AuthenticationContext_EndUser_Assignment", "isEnabled": true, "claimValue": "c1"},
		Fields{"id": "Expiration_Admin_Eligibility", "isExpirationRequired": false, "maximumDuration": "P365D"},
		Fields{"id": "Expiration_Admin_Assignment", "isExpirationRequired": true, "maximumDuration": "P180D"},
	}
}

// PlainRules are the settings of a role that takes nothing but a reason, for eight hours
// at most.
func PlainRules() []any {
	return []any{
		Fields{"id": "Expiration_EndUser_Assignment", "maximumDuration": "PT8H"},
		Fields{"id": "Enablement_EndUser_Assignment", "enabledRules": []any{"Justification"}},
		Fields{"id": "Approval_EndUser_Assignment", "setting": Fields{"isApprovalRequired": false}},
	}
}

// RulesOf are a role's settings: the longest it is active, what it wants (Justification,
// Ticketing and so on), and whether it is approved, by Security Leads.
func RulesOf(longest string, enabled []string, approval bool) []any {
	wanted := make([]any, len(enabled))
	for index, rule := range enabled {
		wanted[index] = rule
	}
	return []any{
		Fields{"id": "Expiration_EndUser_Assignment", "maximumDuration": longest},
		Fields{"id": "Enablement_EndUser_Assignment", "enabledRules": wanted},
		Fields{"id": "Approval_EndUser_Assignment", "setting": Fields{"isApprovalRequired": approval,
			"approvalStages": []any{Fields{"primaryApprovers": []any{Fields{"description": "Security Leads"}}}}}},
	}
}

// EntraRole is an Entra role as Graph lists it among someone's eligible or active roles:
// Global Reader, for the whole directory, with more's fields over those.
func EntraRole(more ...Fields) Fields {
	return EntraRoleAt(Reader, "/", more...)
}

// EntraRoleAt is the Entra role with the id role at a directory scope, as Graph lists it.
func EntraRoleAt(role, scope string, more ...Fields) Fields {
	return over(Fields{"principalId": Me, "roleDefinitionId": role, "directoryScopeId": scope, "memberType": "Direct"}, more)
}

// GroupAccess is membership of Group, as Graph lists it, with more's fields over it.
func GroupAccess(more ...Fields) Fields {
	return GroupAccessOf(Group, "member", more...)
}

// GroupAccessOf is membership (member) or ownership (owner) of a group, as Graph lists it.
func GroupAccessOf(group, access string, more ...Fields) Fields {
	return over(Fields{"principalId": Me, "groupId": group, "accessId": access, "memberType": "Direct"}, more)
}

// AzureRole is the Owner role at Scope as Resource Manager lists it, with properties over
// its own.
func AzureRole(properties ...Fields) Fields {
	return AzureRoleAt("Owner", Scope, Owner, properties...)
}

// AzureRoleAt is an Azure role by name at a scope, with its definition's id, as Resource
// Manager lists it.
func AzureRoleAt(role, scope, definition string, properties ...Fields) Fields {
	own := Fields{
		"principalId": Me, "roleDefinitionId": definition, "scope": scope, "memberType": "Direct",
		"roleEligibilityScheduleId": scope + authorization + "roleEligibilitySchedules/" + Eligibility,
		"expandedProperties": Fields{
			"roleDefinition": Fields{"displayName": role, "id": definition},
			"scope":          Fields{"displayName": "sub-platform-dev", "id": scope},
		},
	}
	return Fields{"id": scope + authorization + "x/" + role, "properties": over(own, properties)}
}

// Activated is item as it is listed once activated: active, through PIM, for an hour.
func Activated(item Fields) Fields {
	return ActivatedSince(item, "2026-09-24T09:00:00Z")
}

// ActivatedSince is item as it is listed once activated, from since (nil for a record
// that does not say).
func ActivatedSince(item Fields, since any) Fields {
	return with(item, Fields{"assignmentType": "Activated", "startDateTime": since})
}

// AskedFor is the request to activate item, as it is listed while it waits.
func AskedFor(item Fields) Fields {
	return Requested(item, "PendingApproval", "selfActivate")
}

// Requested is a request about item, as it is listed: where it has got to (status) and
// what it asks (action: selfActivate, selfDeactivate, adminAssign and so on).
func Requested(item Fields, status, action string) Fields {
	if _, arm := item["properties"]; arm {
		kind := action
		if action == "selfActivate" {
			kind = "SelfActivate"
		}
		return with(item, Fields{"status": status, "requestType": kind})
	}
	return with(item, Fields{"id": "request-1", "status": status, "action": action})
}

// GivenBack is an Azure role that was activated at nine and deactivated two minutes before
// Now, as Resource Manager lists it for some minutes after: assigned, with no end. With it,
// the person's own requests, which say what happened.
func GivenBack(item Fields) (Fields, []Fields) {
	since := "2026-09-24T09:00:00Z"
	left := with(item, Fields{"assignmentType": "Assigned", "startDateTime": since})
	activation := with(item, Fields{"requestType": "SelfActivate", "status": "Provisioned", "createdOn": since,
		"scheduleInfo": Fields{"startDateTime": since}})
	deactivation := with(item, Fields{"requestType": "SelfDeactivate", "status": "Revoked", "createdOn": "2026-09-24T09:58:00Z"})
	activation["id"], deactivation["id"] = "request-1", "request-2"
	return left, []Fields{activation, deactivation}
}

// over is a copy of own with each of more's fields over it.
func over(own Fields, more []Fields) Fields {
	found := maps.Clone(own)
	for _, fields := range more {
		maps.Copy(found, fields)
	}
	return found
}

// with is a copy of item with extra over it: over its properties when it is a Resource
// Manager record, else over the record itself.
func with(item, extra Fields) Fields {
	found := maps.Clone(item)
	if properties, arm := item["properties"].(Fields); arm {
		found["properties"] = over(properties, []Fields{extra})
		return found
	}
	maps.Copy(found, extra)
	return found
}

// Sent is one request that would change something, as the tenant received it.
type Sent struct {
	Method string
	Path   string
	Body   map[string]any
}

// Tenant is a tenant's PIM, as whoever is signed in sees it.
//
// Eligible, Active and Requests hold, by area (entra, groups, azure), what each API lists
// for them, and Rules each area's role settings (a group's owners have those under
// owners, when they are given any of their own). Fail answers every request whose path
// holds a key with its reply. Answers is what the next requests that change something
// come back with, in order (a status, or a whole httpfake.Reply). Once they run out it is
// Provisioned, or Revoked for a deactivation, as the service gives them. A request the
// tenant does not know fails the test.
type Tenant struct {
	Eligible map[string][]Fields
	Active   map[string][]Fields
	Requests map[string][]Fields
	Rules    map[string][]any
	Fail     map[string]httpfake.Reply
	Answers  []any

	t    testing.TB
	mu   sync.Mutex
	sent []Sent
	read []string
}

// New is a tenant with nothing listed, and plain settings for every role.
func New(t testing.TB) *Tenant {
	return &Tenant{
		Eligible: map[string][]Fields{}, Active: map[string][]Fields{}, Requests: map[string][]Fields{},
		Rules: map[string][]any{"entra": PlainRules(), "groups": PlainRules(), "azure": PlainRules()},
		Fail:  map[string]httpfake.Reply{}, t: t,
	}
}

// Sent is every request that would change something, in order.
func (t *Tenant) Sent() []Sent {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Sent(nil), t.sent...)
}

// Read is the path of every request that only read, in order.
func (t *Tenant) Read() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.read...)
}

// Handler answers one request, as the tenant would.
func (t *Tenant) Handler(request *http.Request) httpfake.Reply {
	path := request.URL.Path
	for fragment, reply := range t.Fail {
		if strings.Contains(path, fragment) {
			return reply
		}
	}
	azure := request.URL.Host == armHost
	if request.Method != http.MethodGet {
		return t.change(request, azure)
	}
	t.mu.Lock()
	t.read = append(t.read, path)
	t.mu.Unlock()
	if azure {
		return t.arm(path, request.URL.Query().Get("$filter"))
	}
	return t.graph(path, request.URL.Query().Get("$filter"))
}

// change records a request that changes something, and answers it as told.
func (t *Tenant) change(request *http.Request, azure bool) httpfake.Reply {
	path := request.URL.Path
	wanted, fits := http.MethodPost, path == RolesRequests || path == GroupsRequests
	if azure {
		wanted, fits = http.MethodPut, strings.Contains(path, "/roleAssignmentScheduleRequests/")
	}
	if request.Method != wanted || !fits {
		return t.unexpected(request.Method + " " + path)
	}
	var body map[string]any
	data, _ := io.ReadAll(request.Body)
	if err := json.Unmarshal(data, &body); err != nil {
		t.t.Errorf("%s %s was sent %q, which is not a JSON object", request.Method, path, data)
	}
	t.mu.Lock()
	t.sent = append(t.sent, Sent{request.Method, path, body})
	var answer any = "Provisioned"
	if strings.Contains(strings.ToLower(string(data)), "selfdeactivate") {
		answer = "Revoked"
	}
	if len(t.Answers) > 0 {
		answer, t.Answers = t.Answers[0], t.Answers[1:]
	}
	t.mu.Unlock()
	if reply, whole := answer.(httpfake.Reply); whole {
		return reply
	}
	if azure {
		return httpfake.Status(201, Fields{"properties": Fields{"status": answer}})
	}
	return httpfake.Status(201, Fields{"status": answer})
}

func (t *Tenant) graph(path, asked string) httpfake.Reply {
	listed := map[string][]Fields{
		rolesPath + "roleEligibilityScheduleInstances" + mine: t.Eligible["entra"],
		rolesPath + "roleAssignmentScheduleInstances" + mine:  t.Active["entra"],
		rolesPath + "roleAssignmentScheduleRequests" + mine:   t.Requests["entra"],
		groupsPath + "eligibilityScheduleInstances" + mine:    t.Eligible["groups"],
		groupsPath + "assignmentScheduleInstances" + mine:     t.Active["groups"],
		groupsPath + "assignmentScheduleRequests" + mine:      t.Requests["groups"],
	}
	if items, known := listed[path]; known {
		return page(items)
	}
	switch {
	case path == rolesPath+"roleDefinitions":
		var names []Fields
		for _, role := range roleNames {
			names = append(names, Fields{"id": role[0], "displayName": role[1]})
		}
		return page(names)
	case strings.HasPrefix(path, "/v1.0/groups/"):
		name, known := groupNames[path[strings.LastIndex(path, "/")+1:]]
		if !known {
			return t.unexpected("group " + path)
		}
		return httpfake.JSON(Fields{"displayName": name})
	case path == policiesPath:
		area := "entra"
		if strings.Contains(asked, "scopeType eq 'Group'") {
			area = "groups"
		}
		if _, own := t.Rules["owners"]; own && strings.Contains(asked, "roleDefinitionId eq 'owner'") {
			area = "owners"
		}
		return page([]Fields{{"policy": Fields{"rules": t.Rules[area]}}})
	}
	return t.unexpected("Graph path " + path)
}

func (t *Tenant) arm(path, asked string) httpfake.Reply {
	if strings.HasPrefix(path, authorization) && asked != "asTarget()" && asked != "asApprover()" {
		// As Resource Manager answers asRequestor() at the root, whoever asks.
		return httpfake.Status(http.StatusBadRequest, `{"error": {"code": "InsufficientPermissions", "message": `+
			`"The requestor does not have permissions. Please use $filter=asTarget()"}}`)
	}
	listed := map[string][]Fields{
		authorization + "roleEligibilityScheduleInstances": t.Eligible["azure"],
		authorization + "roleAssignmentScheduleInstances":  t.Active["azure"],
		authorization + "roleAssignmentScheduleRequests":   t.Requests["azure"],
	}
	if items, known := listed[path]; known {
		return page(items)
	}
	switch {
	case strings.HasSuffix(path, authorization+"roleDefinitions"):
		return page([]Fields{{"id": Owner}})
	case strings.HasSuffix(path, authorization+"roleManagementPolicyAssignments"):
		return page([]Fields{{"properties": Fields{"effectiveRules": t.Rules["azure"]}}})
	}
	return t.unexpected("ARM path " + path)
}

// unexpected fails the test for a request the tenant does not know, and answers 404.
func (t *Tenant) unexpected(what string) httpfake.Reply {
	t.t.Errorf("unexpected %s", what)
	return httpfake.GraphError(404, "NotFound", "no fake for "+what)
}

// page is a collection's one page of items.
func page(items []Fields) httpfake.Reply {
	value := make([]any, len(items))
	for index, item := range items {
		value[index] = item
	}
	return httpfake.JSON(Fields{"value": value})
}
