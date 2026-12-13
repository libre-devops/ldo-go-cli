package policy

import (
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// fieldOf is what a rule reads as name on resource.
func fieldOf(t *testing.T, resource object, name string, stars Stars) (Found, error) {
	t.Helper()
	found, err := ResourceFrom(resource, "")
	if err != nil {
		t.Fatal(err)
	}
	return Resolve(found, name, sharedCatalogue(t), stars)
}

func mustField(t *testing.T, resource object, name string, stars Stars) Found {
	t.Helper()
	found, err := fieldOf(t, resource, name, stars)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestAResourceNeedsToBeAnObjectWithAType(t *testing.T) {
	_, err := ResourceFrom([]any{}, "")
	inputError(t, err, "the resource is not a JSON object")
	_, err = ResourceFrom(obj(t, `{"name": "x"}`), "r.json")
	inputError(t, err, "r.json has no type")
}

func TestAResourceGroupIsNamedAsAPolicyRuleNamesIt(t *testing.T) {
	group, err := ResourceFrom(obj(t, `{"type": "Microsoft.Resources/resourceGroups", "id": "`+testGroup+`", "name": "rg-app"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if group.Type != ResourceGroup || group.SubscriptionID() != testSubscription || group.Group() != "rg-app" {
		t.Errorf("%s %s %s", group.Type, group.SubscriptionID(), group.Group())
	}
}

func TestAResourceReadsItsPlaceFromItsID(t *testing.T) {
	child, err := ResourceFrom(obj(t, `{"type": "`+nsgType+`/securityRules", "name": "r", "id": "`+testGroup+`/providers/`+
		nsgType+`/nsg/securityRules/r"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if child.FullName() != "nsg/r" || child.Group() != "rg-app" || child.SubscriptionID() != testSubscription {
		t.Errorf("%s %s %s", child.FullName(), child.Group(), child.SubscriptionID())
	}
	bare, _ := ResourceFrom(obj(t, `{"type": "`+storageType+`", "name": "st"}`), "")
	if bare.ID() != "" || bare.FullName() != "st" || bare.SubscriptionID() != "" || bare.Group() != "" {
		t.Errorf("%s %s %s %s", bare.ID(), bare.FullName(), bare.SubscriptionID(), bare.Group())
	}
}

func TestTheFieldsAzurePolicyReadsItself(t *testing.T) {
	resource := storage(t, "{}")
	for _, pair := range obj(t, `{"location": "East US 2", "kind": "StorageV2", "identity": {"type": "SystemAssigned"}, `+
		`"extendedLocation": {"name": "edge"}, "tags": {"Env": "prd", "a.b": "dots", "it's": "quote"}}`) {
		resource = resource.Set(pair.Key, pair.Value)
	}
	for name, want := range map[string]string{
		"name":                            `"stapp"`,
		"Type":                            `"` + storageType + `"`,
		"kind":                            `"StorageV2"`,
		"location":                        `"eastus2"`,
		"identity.type":                   `"SystemAssigned"`,
		"identity.userAssignedIdentities": `null`,
		"extendedLocation.name":           `"edge"`,
		"extendedLocation.type":           `null`,
		"tags":                            `{"Env":"prd","a.b":"dots","it's":"quote"}`,
		"tags['env']":                     `"prd"`,
		"tags[a.b]":                       `"dots"`,
		"tags['it''s']":                   `"quote"`,
		"tags.missing":                    `null`,
		"fullName":                        `"stapp"`,
	} {
		found := mustField(t, resource, name, nil)
		if compactJSON(found.Value()) != want || found.Collection {
			t.Errorf("%s: %s, want %s", name, compactJSON(found.Value()), want)
		}
	}
}

func TestTagsOnAResourceWithoutAny(t *testing.T) {
	if found := mustField(t, storage(t, "{}"), "tags['env']", nil); found.Value() != nil {
		t.Errorf("%v", found.Value())
	}
}

func TestAnAliasReadsItsPathInAnyCase(t *testing.T) {
	found := mustField(t, storage(t, `{"MinimumTLSVersion": "TLS1_2"}`), tlsAlias, nil)
	if found.Value() != "TLS1_2" || found.FunctionValue() != "TLS1_2" {
		t.Errorf("%v", found)
	}
}

func TestAMissingValueIsNullAndEmptyTextToField(t *testing.T) {
	found := mustField(t, storage(t, "{}"), tlsAlias, nil)
	if compactJSON(found.Values) != "[null]" || found.FunctionValue() != "" {
		t.Errorf("%v", found)
	}
}

func TestAStarAliasIsEveryMember(t *testing.T) {
	found := mustField(t, storage(t, `{"networkAcls": {"ipRules": [{"value": "a"}, {"other": 1}, {"value": "c"}]}}`), ipValues, nil)
	if !found.Collection || compactJSON(found.Values) != `["a",null,"c"]` || compactJSON(found.FunctionValue()) != `["a",null,"c"]` {
		t.Errorf("%v", found)
	}
}

func TestAStarAliasOfAMissingArrayHasNoMembers(t *testing.T) {
	found := mustField(t, storage(t, "{}"), ipValues, nil)
	if len(found.Values) != 0 || !found.Collection {
		t.Errorf("%v", found)
	}
	if found := mustField(t, storage(t, `{"networkAcls": {"ipRules": "not a list"}}`), ipValues, nil); len(found.Values) != 0 {
		t.Errorf("%v", found)
	}
}

func TestAnAliasOfAnotherTypeReadsNothing(t *testing.T) {
	other := obj(t, `{"type": "`+nsgType+`", "name": "nsg", "properties": {"minimumTlsVersion": "TLS1_0"}}`)
	if found := mustField(t, other, tlsAlias, nil); compactJSON(found.Values) != "[null]" {
		t.Errorf("%v", found)
	}
	if found := mustField(t, other, ipValues, nil); len(found.Values) != 0 || !found.Collection {
		t.Errorf("%v", found)
	}
}

func TestABoundStarReadsTheMemberAlone(t *testing.T) {
	resource := obj(t, `{"type": "`+nsgType+`", "name": "nsg", "properties": {"securityRules": [{"properties": {"access": "Allow"}}]}}`)
	stars := Stars{"properties.securityrules[*]": obj(t, `{"properties": {"access": "Deny"}}`)}
	found := mustField(t, resource, nsgRules+".access", stars)
	if compactJSON(found.Values) != `["Deny"]` || found.Collection || compactJSON(found.FunctionValue()) != `["Deny"]` {
		t.Errorf("%v", found)
	}
}

func TestNamesThatAreNeitherAFieldNorAKnownAlias(t *testing.T) {
	for name, message := range map[string]string{
		"properties.minimumTlsVersion":  "is not a field a policy rule can name",
		storageType + "/nonsense":       "is not an alias of Microsoft.Storage/storageAccounts",
		"Microsoft.Web/sites/httpsOnly": "is not in the aliases given",
	} {
		_, err := fieldOf(t, storage(t, "{}"), name, nil)
		inputError(t, err, message)
		if strings.Contains(message, "aliases given") &&
			!strings.Contains(errs.HintOf(err), "azure policy aliases Microsoft.Web --save aliases.json") {
			t.Errorf("hint: %s", errs.HintOf(err))
		}
	}
}

func TestPathsThatCannotBeFollowedAndCountsOfWhatIsNotAnArray(t *testing.T) {
	_, err := PathSegments(Alias{Name: storageType + "/odd", Path: "properties.list[0].name", ResourceType: storageType})
	inputError(t, err, "cannot be followed offline")
	catalogue := sharedCatalogue(t)
	ips, _ := catalogue.Alias(ipValues)
	_, err = StarPrefix(ips)
	inputError(t, err, "count.field must be an alias of an array's members")
	rules, _ := catalogue.Alias(nsgRules)
	if prefix, err := StarPrefix(rules); err != nil || strings.Join(prefix, ".") != "properties.securityrules[*]" {
		t.Errorf("%v %v", prefix, err)
	}
	if !under([]string{"properties"}, []string{"Properties", "x"}) || under([]string{"a", "b"}, []string{"a"}) {
		t.Error("under")
	}
	if normalLocation(nil) != nil {
		t.Error("normalLocation")
	}
	if _, isTag := TagName("name"); isTag {
		t.Error("TagName")
	}
}
