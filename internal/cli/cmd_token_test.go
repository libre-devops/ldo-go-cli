package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
)

func TestTokenChecksWhatTheFeaturesNeed(t *testing.T) {
	h := newHarness(t, nil)
	out := h.ok("entra", "token", "graph")
	contains(t, out, "graph token for profile dev (azure-cli)", "PASS    expiry", "PASS    audience",
		"WARN    permissions: hunting")
	contains(t, h.err.String(), "Signature not verified")
	if strings.Contains(out, tokenfake.JWT(h.tokens.Claims)) {
		t.Error("the token was printed without --raw")
	}
}

// covered is what each of the Graph token's permission checks comes to, by its feature, for a
// token with these scopes.
func covered(t *testing.T, scopes string) map[string]string {
	t.Helper()
	h := newHarness(t, nil)
	h.tokens.Claims["scp"] = scopes
	var record struct {
		Checks []struct{ Name, Status string }
	}
	if err := json.Unmarshal([]byte(h.ok("entra", "token", "graph", "-o", "json")), &record); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, check := range record.Checks {
		if feature, isPermission := strings.CutPrefix(check.Name, "permissions: "); isPermission {
			found[feature] = check.Status
		}
	}
	return found
}

// Graph gives a PIM role's id alone, so a token that reads who is eligible and not what the
// roles are called does not cover the command, which shows both.
func TestTokenSaysWhetherItReadsTheNamesPIMShows(t *testing.T) {
	without := covered(t, "RoleEligibilitySchedule.Read.Directory PrivilegedEligibilitySchedule.Read.AzureADGroup")
	if without["pim entra eligible"] != "warn" || without["pim groups eligible"] != "pass" || without["pim groups names"] != "warn" {
		t.Errorf("without the names: %v", without)
	}
	with := covered(t, "RoleEligibilitySchedule.Read.Directory RoleManagement.Read.Directory Group.ReadBasic.All")
	if with["pim entra eligible"] != "pass" || with["pim groups names"] != "pass" {
		t.Errorf("with the names: %v", with)
	}
}

func TestTokenSaysWhetherItCoversTheMessageCenterAndPlanner(t *testing.T) {
	reads := covered(t, "ServiceMessage.Read.All Tasks.Read")
	if reads["Message Center posts"] != "pass" || reads["planner plans and tasks"] != "pass" || reads["planner tasks created"] != "warn" {
		t.Errorf("a token that only reads: %v", reads)
	}
	if writes := covered(t, "Tasks.ReadWrite"); writes["Message Center posts"] != "warn" || writes["planner tasks created"] != "pass" {
		t.Errorf("a token that raises tasks: %v", writes)
	}
}

func TestTokenRawPrintsOnlyTheToken(t *testing.T) {
	h := newHarness(t, nil)
	if out := strings.TrimSpace(h.ok("graph", "token", "--raw")); out != tokenfake.JWT(h.tokens.Claims) {
		t.Errorf("raw %q", out)
	}
}

func TestTokenRawRefusesAFailingToken(t *testing.T) {
	h := newHarness(t, nil)
	h.tokens.Claims["exp"] = float64(testNow.Add(-time.Hour).Unix())
	stderr := h.fails(1, "graph", "token", "--raw")
	contains(t, stderr, "FAIL    expiry")
	if h.out.Len() != 0 {
		t.Errorf("stdout %q", h.out.String())
	}
}

func TestTokenStrictFailsOnAWarning(t *testing.T) {
	h := newHarness(t, nil)
	h.fails(1, "graph", "token", "--strict")
}

func TestTokenRequireNamesTheMissingOne(t *testing.T) {
	h := newHarness(t, nil)
	h.fails(1, "graph", "token", "--require", "Device.Read.All")
	contains(t, h.out.String(), "FAIL    requires Device.Read.All")
}

func TestTokenAsJSON(t *testing.T) {
	h := newHarness(t, nil)
	var record map[string]any
	if err := json.Unmarshal([]byte(h.ok("graph", "token", "-o", "json")), &record); err != nil {
		t.Fatal(err)
	}
	if record["valid"] != true || record["claims"].(map[string]any)["tid"] != testTenant {
		t.Errorf("record %v", record)
	}
	first := record["checks"].([]any)[0].(map[string]any)
	if first["name"] != "expiry" || first["status"] != "pass" {
		t.Errorf("check %v", first)
	}
}

func TestTokenForAnUnknownResource(t *testing.T) {
	h := newHarness(t, nil)
	contains(t, h.fails(1, "entra", "token", "nope"), `unknown resource "nope"`, "use one of arm, graph")
}

func TestInspectTokenReadsStdin(t *testing.T) {
	h := newHarness(t, nil)
	h.stdin = "Bearer " + tokenfake.JWT(userClaims(testTenant))
	out := h.ok("entra", "inspect-token", "--resource", "graph", "--tenant", testTenant, "--all-claims")
	contains(t, out, "Principal     ana@corp.example (user)", "PASS    tenant", "app_displayname")
}

func TestInspectTokenWithNothingGiven(t *testing.T) {
	h := newHarness(t, nil)
	contains(t, h.fails(1, "entra", "inspect-token"), "no token given")
}

func TestInspectTokenForAnotherTenantFails(t *testing.T) {
	h := newHarness(t, nil)
	h.fails(1, "entra", "inspect-token", tokenfake.JWT(userClaims(otherTenant)), "--tenant", testTenant)
	contains(t, h.out.String(), "FAIL    tenant")
}

func TestSignOutOfAnAzureCLIProfileSaysWhoKeepsIt(t *testing.T) {
	h := newHarness(t, nil)
	contains(t, h.fails(1, "entra", "sign-out"), "uses the Azure CLI's sign-in", "az logout")
}

func TestSignOutOfAMemoryProfileHasNothingToForget(t *testing.T) {
	h := newHarness(t, nil)
	h.ok("entra", "sign-out", "-p", "other")
	contains(t, h.err.String(), `keeps no sign-in (token_cache = "memory")`)
}

func TestSignOutOfAnApplicationSaysNoneIsKeptWithoutItsSecret(t *testing.T) {
	h := newHarness(t, nil)
	h.config(`
[microsoft.profiles.app]
tenant_id = "` + testTenant + `"
auth = "client-secret"
client_id = "44444444-4444-4444-4444-444444444444"
client_secret_keychain = "soc-app"
`)
	h.rt.Keychain = func(keychain.Options) keychain.Store {
		t.Error("the keychain was opened")
		return h.keychain
	}
	h.ok("entra", "sign-out", "-p", "app")
	contains(t, h.err.String(), "No sign-in was kept for app")
}
