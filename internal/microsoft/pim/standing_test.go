package pim

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/pimfake"
)

// How one role is picked out of what the PIM APIs list for whoever is signed in.

// listing sets one thing a fake tenant lists.
type listing func(*pimfake.Tenant)

// listed says what a tenant lists for whoever is signed in, named as "eligible_entra",
// "active_groups" or "requests_azure".
func listed(name string, items ...pimfake.Fields) listing {
	kind, area, _ := strings.Cut(name, "_")
	return func(tenant *pimfake.Tenant) {
		switch kind {
		case "eligible":
			tenant.Eligible[area] = items
		case "active":
			tenant.Active[area] = items
		case "requests":
			tenant.Requests[area] = items
		default:
			panic("no such list: " + name)
		}
	}
}

// ruled gives an area's roles their settings (owners for a group's owners).
func ruled(area string, rules []any) listing {
	return func(tenant *pimfake.Tenant) { tenant.Rules[area] = rules }
}

// pimTenant is both clients on a tenant listing what the listings say, the tenant, and
// every request it was sent.
type pimTenant struct {
	graph     *GraphClient
	azure     *AzureClient
	tenant    *pimfake.Tenant
	transport *httpfake.Transport
}

// pimOn is the clients on a tenant listing what the listings say.
func pimOn(t *testing.T, listings ...listing) pimTenant {
	t.Helper()
	tenant := pimfake.New(t)
	for _, set := range listings {
		set(tenant)
	}
	built, transport := api(t, tenant.Handler)
	graph, err := NewGraph(built)
	if err != nil {
		t.Fatal(err)
	}
	azure, err := NewAzure(built)
	if err != nil {
		t.Fatal(err)
	}
	return pimTenant{graph, azure, tenant, transport}
}

// pimClients are both clients on a tenant listing what the listings say, and the tenant.
func pimClients(t *testing.T, listings ...listing) (*GraphClient, *AzureClient, *pimfake.Tenant) {
	t.Helper()
	on := pimOn(t, listings...)
	return on.graph, on.azure, on.tenant
}

// refused fails the test unless err is of kind and says text.
func refused(t *testing.T, err error, kind errs.Kind, text string) {
	t.Helper()
	if !errs.Is(err, kind) || !strings.Contains(err.Error(), text) {
		t.Fatalf("error %v, want a %s error saying %q", err, kind, text)
	}
}

// hinted fails the test unless err's hint is hint.
func hinted(t *testing.T, err error, hint string) {
	t.Helper()
	if errs.HintOf(err) != hint {
		t.Fatalf("hint %q, want %q", errs.HintOf(err), hint)
	}
}

// entraListed is what Graph lists of Entra roles, read as the client reads it.
func entraListed(t *testing.T, listings ...listing) Listed {
	t.Helper()
	graph, _, _ := pimClients(t, listings...)
	ctx := context.Background()
	eligible, err := graph.RoleEligible(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	active, err := graph.RoleActive(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	requests, err := graph.RoleRequests(ctx, false, "")
	if err != nil {
		t.Fatal(err)
	}
	return Listed{Eligible: eligible, Active: active, Requests: requests}
}

// entraAt is where an Entra role stands at a directory scope (nil for none named).
func entraAt(t *testing.T, roleID string, scope *string, listings ...listing) (Standing, error) {
	t.Helper()
	return EntraStanding(roleID, "Global Reader", entraListed(t, listings...), scope)
}

// entra is where Global Reader stands, with no directory scope named.
func entra(t *testing.T, listings ...listing) Standing {
	t.Helper()
	found, err := entraAt(t, pimfake.Reader, nil, listings...)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// groupOf is where being access of a group, by name or id, stands.
func groupOf(t *testing.T, name, access string, listings ...listing) (Standing, error) {
	t.Helper()
	graph, _, _ := pimClients(t, listings...)
	ctx := context.Background()
	eligible, err := graph.GroupEligible(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	active, err := graph.GroupActive(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	requests, err := graph.GroupRequests(ctx, false, "")
	if err != nil {
		t.Fatal(err)
	}
	return GroupStanding(name, access, Listed{Eligible: eligible, Active: active, Requests: requests})
}

// group is where membership of Platform Admins stands.
func group(t *testing.T, listings ...listing) Standing {
	t.Helper()
	found, err := groupOf(t, "Platform Admins", "member", listings...)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// azureAt is where an Azure role, by name, stands at a scope.
func azureAt(t *testing.T, role, scope string, listings ...listing) (Standing, error) {
	t.Helper()
	_, client, _ := pimClients(t, listings...)
	ctx := context.Background()
	eligible, err := client.Eligible(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	active, err := client.Active(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	requests, err := client.Requests(ctx, false, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return AzureStanding(role, scope, Listed{Eligible: eligible, Active: active, Requests: requests})
}

// azure is where Owner stands at the fake's subscription.
func azure(t *testing.T, listings ...listing) Standing {
	t.Helper()
	found, err := azureAt(t, "Owner", pimfake.Scope, listings...)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// place is the five things that say which role a standing is of.
func place(found Standing) [5]string {
	return [5]string{found.Area, found.Role, found.Scope, found.RoleID, found.Place}
}

func text(value string) *string { return &value }

// Entra roles.

func TestAnEligibleEntraRoleStandsAtItsDirectoryScope(t *testing.T) {
	found := entra(t, listed("eligible_entra", pimfake.EntraRole()))
	if place(found) != [5]string{"entra", "Global Reader", "/", pimfake.Reader, "/"} {
		t.Fatalf("stands %v", place(found))
	}
	if found.Eligible == nil || found.Active != nil || found.Waiting != nil || !NeedsSettings(found) {
		t.Fatalf("stands %+v", found)
	}
}

func TestARoleWithNoDirectoryScopeGivenIsAtTheWholeDirectory(t *testing.T) {
	found := entra(t, listed("eligible_entra", pimfake.EntraRole(pimfake.Fields{"directoryScopeId": nil})))
	if found.Place != "/" {
		t.Fatalf("place %q", found.Place)
	}
}

func TestAnActiveEntraRoleIsFoundWithHowItIsHeld(t *testing.T) {
	found := entra(t, listed("eligible_entra", pimfake.EntraRole()), listed("active_entra", pimfake.Activated(pimfake.EntraRole())))
	if found.Active == nil || !found.Active.Activated() || NeedsSettings(found) {
		t.Fatalf("stands %+v", found)
	}
}

func TestARoleHeldBothWaysIsHeldByActivationWhichCanBeUndone(t *testing.T) {
	outright := pimfake.EntraRole(pimfake.Fields{"assignmentType": "Assigned"})
	found := entra(t, listed("active_entra", outright, pimfake.Activated(pimfake.EntraRole())))
	if !found.Active.Activated() || found.Eligible != nil {
		t.Fatalf("stands %+v", found)
	}
}

func TestARoleAssignedOutrightIsActiveButNotActivated(t *testing.T) {
	found := entra(t, listed("active_entra", pimfake.EntraRole(pimfake.Fields{"assignmentType": "Assigned"})))
	if found.Active == nil || found.Active.Activated() {
		t.Fatalf("stands %+v", found)
	}
}

func TestAnotherRoleOfMineIsNotThisOne(t *testing.T) {
	_, err := entraAt(t, pimfake.Reader, nil, listed("eligible_entra", pimfake.EntraRoleAt(pimfake.SecurityAdmin, "/")))
	refused(t, err, errs.NotFound, "neither hold nor can activate the Entra role")
}

func TestARoleIDIsMatchedWhateverItsCase(t *testing.T) {
	found, err := entraAt(t, strings.ToUpper(pimfake.Reader), nil, listed("eligible_entra", pimfake.EntraRole()))
	if err != nil || found.Eligible == nil {
		t.Fatalf("stands %+v, error %v", found, err)
	}
}

func TestARoleAtTwoDirectoryScopesNeedsOneNamed(t *testing.T) {
	both := listed("eligible_entra", pimfake.EntraRole(), pimfake.EntraRoleAt(pimfake.Reader, pimfake.Unit))
	_, err := entraAt(t, pimfake.Reader, nil, both)
	refused(t, err, errs.Ambiguous, "2 directory scopes")
	hinted(t, err, "say which with --directory-scope: /, "+pimfake.Unit)
	found, err := entraAt(t, pimfake.Reader, text(strings.ToUpper(pimfake.Unit)), both)
	if err != nil || found.Place != pimfake.Unit || found.Eligible.Raw["directoryScopeId"] != pimfake.Unit {
		t.Fatalf("stands %+v, error %v", found, err)
	}
}

func TestADirectoryScopeTheRoleIsNotMineAtIsRefusedSayingWhereItIs(t *testing.T) {
	_, err := entraAt(t, pimfake.Reader, text(" "+pimfake.Unit+" "), listed("eligible_entra", pimfake.EntraRole()))
	refused(t, err, errs.NotFound, "Global Reader at "+pimfake.Unit)
	hinted(t, err, "it is yours at: /")
}

func TestADirectoryScopeForARoleThatIsNotMineAnywhereSaysToListThem(t *testing.T) {
	_, err := entraAt(t, pimfake.Reader, text(pimfake.Unit), listed("eligible_entra"))
	if !errs.Is(err, errs.NotFound) || !strings.Contains(errs.HintOf(err), "eligible command") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestActiveAtOneScopeIsNotActiveAtAnother(t *testing.T) {
	found, err := entraAt(t, pimfake.Reader, text("/"), listed("eligible_entra", pimfake.EntraRole()),
		listed("active_entra", pimfake.Activated(pimfake.EntraRoleAt(pimfake.Reader, pimfake.Unit))))
	if err != nil || found.Active != nil {
		t.Fatalf("stands %+v, error %v", found, err)
	}
}

func TestOnlyMyOwnWaitingActivationOfThisRoleHereCounts(t *testing.T) {
	cases := []struct {
		name    string
		request pimfake.Fields
		waits   bool
	}{
		{"waiting", pimfake.AskedFor(pimfake.EntraRole()), true},
		{"done", pimfake.Requested(pimfake.EntraRole(), "Provisioned", "selfActivate"), false},
		{"an assignment", pimfake.Requested(pimfake.EntraRole(), "PendingApproval", "adminAssign"), false},
		{"a deactivation", pimfake.Requested(pimfake.EntraRole(), "PendingApproval", "selfDeactivate"), false},
		{"other role", pimfake.AskedFor(pimfake.EntraRoleAt(pimfake.SecurityAdmin, "/")), false},
		{"other scope", pimfake.AskedFor(pimfake.EntraRoleAt(pimfake.Reader, pimfake.Unit)), false},
		{"case", pimfake.Requested(pimfake.EntraRole(), "pendingapproval", "SELFACTIVATE"), true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			found := entra(t, listed("eligible_entra", pimfake.EntraRole()), listed("requests_entra", test.request))
			if (found.Waiting != nil) != test.waits || NeedsSettings(found) == test.waits {
				t.Fatalf("waiting %v, needs settings %v", found.Waiting, NeedsSettings(found))
			}
		})
	}
}

// Groups.

func TestAGroupIsFoundByItsNameOrItsID(t *testing.T) {
	byName, err := groupOf(t, "platform admins", "member", listed("eligible_groups", pimfake.GroupAccess()))
	if err != nil {
		t.Fatal(err)
	}
	byID, err := groupOf(t, strings.ToUpper(pimfake.Group), "member", listed("eligible_groups", pimfake.GroupAccess()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(byName, byID) {
		t.Fatalf("by name %+v, by id %+v", byName, byID)
	}
	if place(byName) != [5]string{"groups", "member", "Platform Admins", "member", pimfake.Group} {
		t.Fatalf("stands %v", place(byName))
	}
}

func TestMembershipAndOwnershipAreDifferentThings(t *testing.T) {
	mine := listed("eligible_groups", pimfake.GroupAccessOf(pimfake.Group, "owner"))
	owned, err := groupOf(t, "Platform Admins", "owner", mine)
	if err != nil || owned.Role != "owner" {
		t.Fatalf("stands %+v, error %v", owned, err)
	}
	_, err = groupOf(t, "Platform Admins", "member", mine)
	refused(t, err, errs.NotFound, "not a member of a group 'Platform Admins'")
	if !strings.Contains(errs.HintOf(err), "--owner") {
		t.Fatalf("hint %q", errs.HintOf(err))
	}
}

func TestNotBeingAnOwnerSaysAnOwner(t *testing.T) {
	_, err := groupOf(t, "Platform Admins", "owner", listed("eligible_groups", pimfake.GroupAccess()))
	refused(t, err, errs.NotFound, "not an owner of a group")
}

func TestTwoGroupsOfOneNameNeedAnID(t *testing.T) {
	both := listed("eligible_groups", pimfake.GroupAccess(), pimfake.GroupAccessOf(pimfake.OtherGroup, "member"))
	_, err := groupOf(t, "Platform Admins", "member", both)
	refused(t, err, errs.Ambiguous, "2 of your groups are named")
	hinted(t, err, "give the group's object id: "+pimfake.Group+", "+pimfake.OtherGroup)
	found, err := groupOf(t, pimfake.OtherGroup, "member", both)
	if err != nil || found.Place != pimfake.OtherGroup {
		t.Fatalf("stands %+v, error %v", found, err)
	}
}

func TestAGroupMembershipActiveAndWaiting(t *testing.T) {
	found := group(t, listed("eligible_groups", pimfake.GroupAccess()),
		listed("active_groups", pimfake.Activated(pimfake.GroupAccess())),
		listed("requests_groups", pimfake.AskedFor(pimfake.GroupAccess())))
	if !found.Active.Activated() || found.Waiting == nil {
		t.Fatalf("stands %+v", found)
	}
}

func TestARequestForSomethingElseOfAGroupIsNotThisOne(t *testing.T) {
	cases := map[string]pimfake.Fields{
		"ownership":     pimfake.AskedFor(pimfake.GroupAccessOf(pimfake.Group, "owner")),
		"another group": pimfake.AskedFor(pimfake.GroupAccessOf(pimfake.OtherGroup, "member")),
	}
	for name, request := range cases {
		t.Run(name, func(t *testing.T) {
			found := group(t, listed("eligible_groups", pimfake.GroupAccess()), listed("requests_groups", request))
			if found.Waiting != nil {
				t.Fatalf("waiting %+v", found.Waiting)
			}
		})
	}
}

// Azure roles.

// otherDefinition is the Owner role's id with its first part replaced: another role.
func otherDefinition(part string) string {
	return strings.Replace(pimfake.Owner, "8e3af657", part, 1)
}

func TestAnAzureRoleStandsAtTheScopeAskedFor(t *testing.T) {
	found, err := azureAt(t, "owner", strings.ToUpper(pimfake.Scope), listed("eligible_azure", pimfake.AzureRole()))
	if err != nil {
		t.Fatal(err)
	}
	if place(found) != [5]string{"azure", "Owner", "sub-platform-dev", pimfake.Owner, pimfake.Scope} || !NeedsSettings(found) {
		t.Fatalf("stands %v", place(found))
	}
}

func TestAnAzureRoleElsewhereIsRefusedSayingWhereItIs(t *testing.T) {
	_, err := azureAt(t, "Owner", pimfake.OtherScope, listed("eligible_azure", pimfake.AzureRole()))
	refused(t, err, errs.NotFound, "Owner at "+pimfake.OtherScope)
	hinted(t, err, "it is yours at: "+pimfake.Scope)
}

func TestAnAzureRoleThatIsNotMineAtAllSaysToListThem(t *testing.T) {
	_, err := azureAt(t, "Contributor", pimfake.Scope, listed("eligible_azure", pimfake.AzureRole()))
	if !errs.Is(err, errs.NotFound) || !strings.Contains(errs.HintOf(err), "eligible command") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestAnAzureRoleActiveAndWaitingByItsDefinitionAndScope(t *testing.T) {
	other := pimfake.AzureRoleAt("Owner", pimfake.Scope, otherDefinition("00000000"))
	found := azure(t, listed("eligible_azure", pimfake.AzureRole()),
		listed("active_azure", pimfake.Activated(pimfake.AzureRole()), pimfake.Activated(other)),
		listed("requests_azure", pimfake.AskedFor(pimfake.AzureRole())))
	if arm(found.Active.Raw, "roleDefinitionId") != pimfake.Owner || found.Waiting == nil {
		t.Fatalf("stands %+v", found)
	}
}

func TestAnAzureRequestForSomethingElseIsNotThisOne(t *testing.T) {
	cases := map[string]pimfake.Fields{
		"another role":   pimfake.AskedFor(pimfake.AzureRoleAt("Owner", pimfake.Scope, otherDefinition("00000000"))),
		"another scope":  pimfake.AskedFor(pimfake.AzureRoleAt("Owner", pimfake.OtherScope, pimfake.Owner)),
		"done":           pimfake.Requested(pimfake.AzureRole(), "Provisioned", "selfActivate"),
		"a deactivation": pimfake.Requested(pimfake.AzureRole(), "PendingApproval", "SelfDeactivate"),
	}
	for name, request := range cases {
		t.Run(name, func(t *testing.T) {
			found := azure(t, listed("eligible_azure", pimfake.AzureRole()), listed("requests_azure", request))
			if found.Waiting != nil {
				t.Fatalf("waiting %+v", found.Waiting)
			}
		})
	}
}

func TestAHintNamesTenPlacesAndSaysThereAreMore(t *testing.T) {
	var units []pimfake.Fields
	for number := range 12 {
		units = append(units, pimfake.EntraRoleAt(pimfake.Reader, fmt.Sprintf("/administrativeUnits/%d", number)))
	}
	_, err := entraAt(t, pimfake.Reader, nil, listed("eligible_entra", units...))
	hint := errs.HintOf(err)
	if !errs.Is(err, errs.Ambiguous) || !strings.HasSuffix(hint, "/administrativeUnits/9, ...") ||
		strings.Contains(hint, "/administrativeUnits/10") {
		t.Fatalf("error %v, hint %q", err, hint)
	}
}

func TestARoleIsCalledByItsNameAndAGroupByWhatOneIsOfIt(t *testing.T) {
	if name := entra(t, listed("eligible_entra", pimfake.EntraRole())).Name(); name != "Global Reader" {
		t.Errorf("the Entra role is called %q", name)
	}
	if name := azure(t, listed("eligible_azure", pimfake.AzureRole())).Name(); name != "Owner" {
		t.Errorf("the Azure role is called %q", name)
	}
	if name := group(t, listed("eligible_groups", pimfake.GroupAccess())).Name(); name != "member of Platform Admins" {
		t.Errorf("membership is called %q", name)
	}
	owned, err := groupOf(t, "Platform Admins", "owner", listed("eligible_groups", pimfake.GroupAccessOf(pimfake.Group, "owner")))
	if err != nil || owned.Name() != "owner of Platform Admins" {
		t.Errorf("ownership is called %q, error %v", owned.Name(), err)
	}
}

func TestAGroupWhoseNameCannotBeReadIsFoundByItsID(t *testing.T) {
	_, err := groupOf(t, "Some other group", "member", listed("eligible_groups", pimfake.GroupAccess()))
	if !errs.Is(err, errs.NotFound) || !strings.Contains(errs.HintOf(err), "give a group's object id") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestAnAzureRoleIsOneRoleWhateverScopeItsDefinitionIsWrittenUnder(t *testing.T) {
	tenantWide := "/providers/Microsoft.Authorization/roleDefinitions/" + pimfake.Owner[strings.LastIndex(pimfake.Owner, "/")+1:]
	held := pimfake.Activated(pimfake.AzureRoleAt("Owner", pimfake.Scope, strings.ToUpper(tenantWide)))
	found := azure(t, listed("eligible_azure", pimfake.AzureRole()), listed("active_azure", held))
	if found.RoleID != pimfake.Owner || found.Active == nil {
		t.Fatalf("stands %+v", found)
	}
	asked := pimfake.AskedFor(pimfake.AzureRoleAt("Owner", pimfake.Scope, tenantWide))
	if azure(t, listed("eligible_azure", pimfake.AzureRole()), listed("requests_azure", asked)).Waiting == nil {
		t.Fatal("the request was not found to wait")
	}
}

func TestTwoAzureRolesOfOneNameAreNotTakenForOne(t *testing.T) {
	other := otherDefinition("acdd72a7")
	held := pimfake.Activated(pimfake.AzureRoleAt("Owner", pimfake.Scope, other))
	found := azure(t, listed("eligible_azure", pimfake.AzureRole()), listed("active_azure", held))
	if found.Eligible == nil || found.Active != nil {
		t.Fatalf("stands %+v", found)
	}
	asked := pimfake.AskedFor(pimfake.AzureRoleAt("Owner", pimfake.Scope, other))
	if waits := azure(t, listed("eligible_azure", pimfake.AzureRole()), listed("requests_azure", asked)).Waiting; waits != nil {
		t.Fatalf("waiting %+v", waits)
	}
}

func TestADefinitionThatIsNotAnIDIsComparedAsItIs(t *testing.T) {
	eligible := listed("eligible_azure", pimfake.AzureRoleAt("Owner", pimfake.Scope, "Owner"))
	held := pimfake.Activated(pimfake.AzureRoleAt("Owner", pimfake.Scope, "owner"))
	if found := azure(t, eligible, listed("active_azure", held)); found.Active == nil {
		t.Fatalf("stands %+v", found)
	}
	other := pimfake.Activated(pimfake.AzureRoleAt("Owner", pimfake.Scope, "reader"))
	if found := azure(t, eligible, listed("active_azure", other)); found.Active != nil {
		t.Fatalf("stands %+v", found)
	}
}

func TestANameAndAScopeAreMatchedWhateverTheSpaceAroundThem(t *testing.T) {
	found, err := azureAt(t, " Owner ", " "+pimfake.Scope+" ", listed("eligible_azure", pimfake.AzureRole()))
	if err != nil || found.Role != "Owner" || found.Place != pimfake.Scope {
		t.Fatalf("stands %+v, error %v", found, err)
	}
}

// propertiesOf are the properties of a Resource Manager record, to change.
func propertiesOf(item pimfake.Fields) pimfake.Fields { return item["properties"].(pimfake.Fields) }

func TestAnAzureRoleJustGivenBackIsNotHeldThoughItIsStillListed(t *testing.T) {
	left, requests := pimfake.GivenBack(pimfake.AzureRole())
	found := azure(t, listed("eligible_azure", pimfake.AzureRole()), listed("active_azure", left), listed("requests_azure", requests...))
	if found.Active != nil || found.Eligible == nil || !found.GivenBack || NeedsSettings(found) {
		t.Fatalf("stands %+v", found)
	}
}

func TestAnAzureRoleGivenBackAndActivatedSinceIsHeld(t *testing.T) {
	left, requests := pimfake.GivenBack(pimfake.AzureRole())
	again := pimfake.ActivatedSince(pimfake.AzureRole(), "2026-09-24T09:59:00Z")
	again["id"] = "again"
	found := azure(t, listed("active_azure", left, again), listed("requests_azure", requests...))
	if found.Active == nil || !found.Active.Activated() || found.GivenBack {
		t.Fatalf("stands %+v", found)
	}
}

func TestTheStartsOfAnActivationAndItsRoleMayBeAMomentApart(t *testing.T) {
	left, requests := pimfake.GivenBack(pimfake.AzureRole())
	propertiesOf(requests[0])["scheduleInfo"] = pimfake.Fields{"startDateTime": "2026-09-24T09:00:01.4464317Z"}
	if found := azure(t, listed("active_azure", left), listed("requests_azure", requests...)); found.Active != nil {
		t.Fatalf("held %+v", found.Active)
	}
}

func TestAnAzureRoleAssignedOutrightIsHeldWhateverWasActivatedBesideIt(t *testing.T) {
	both := func(requests []pimfake.Fields, key, value string) []pimfake.Fields {
		for _, request := range requests {
			propertiesOf(request)[key] = value
		}
		return requests
	}
	cases := map[string]func(left pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields{
		"assigned before the activation": func(left pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields {
			propertiesOf(left)["startDateTime"] = "2026-01-01T00:00:00Z"
			return requests
		},
		"the deactivation was refused": func(_ pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields {
			propertiesOf(requests[1])["status"] = "Failed"
			return requests
		},
		"the deactivation came before it": func(_ pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields {
			propertiesOf(requests[1])["createdOn"] = "2026-09-24T08:00:00Z"
			return requests
		},
		"no deactivation was asked for": func(_ pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields { return requests[:1] },
		"no requests were read":         func(pimfake.Fields, []pimfake.Fields) []pimfake.Fields { return nil },
		"another role's requests": func(_ pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields {
			return both(requests, "roleDefinitionId", otherDefinition("11111111"))
		},
		"requests at another scope": func(_ pimfake.Fields, requests []pimfake.Fields) []pimfake.Fields {
			return both(requests, "scope", pimfake.OtherScope)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			left, requests := pimfake.GivenBack(pimfake.AzureRole())
			requests = change(left, requests)
			found := azure(t, listed("active_azure", left), listed("requests_azure", requests...))
			if found.Active == nil || found.Active.Activated() || found.GivenBack {
				t.Fatalf("stands %+v", found)
			}
		})
	}
}
