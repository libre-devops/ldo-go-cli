package coverage_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
	"github.com/libre-devops/ldo-go-cli/internal/terraform/coverage"
)

// bucket is the schema's block for example_bucket.
func bucket(t *testing.T) fields.Object {
	t.Helper()
	var whole map[string]any
	if err := json.Unmarshal([]byte(terraformfake.CoverageSchema(t)), &whole); err != nil {
		t.Fatal(err)
	}
	provider := fields.Map(fields.Map(whole["provider_schemas"])[terraformfake.Example])
	return fields.Map(fields.Map(fields.Map(provider["resource_schemas"])["example_bucket"])["block"])
}

func gapsOf(t *testing.T, block fields.Object, text, prefix string) []coverage.Gap {
	t.Helper()
	body, err := terraform.Read("resource \"example_bucket\" \"this\" {\n" + text + "\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	return coverage.Gaps(block, &body.Blocks[0].Body, prefix)
}

func TestArgumentsComeInNameOrderThenTheBlocksEachWithWhatIsInsideIt(t *testing.T) {
	got := gapsOf(t, bucket(t), "name = \"a\"\nlogging {\n}\nversioning {\n}", "")
	want := []coverage.Gap{
		{Kind: coverage.LeftOut, Path: "acl"}, {Kind: coverage.Missing, Path: "region"}, {Kind: coverage.Missing, Path: "rule"},
		{Kind: coverage.Missing, Path: "tags"}, {Kind: coverage.LeftOut, Path: "grant"}, {Kind: coverage.Missing, Path: "lifecycle_rule"},
		{Kind: coverage.Missing, Path: "logging.prefix"}, {Kind: coverage.Missing, Path: "logging.target"},
		{Kind: coverage.NoTimeouts, Path: "timeouts"}, {Kind: coverage.Missing, Path: "versioning.enabled"},
		{Kind: coverage.Missing, Path: "versioning.mfa_delete"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestWhatTheProviderDoesNotHaveComesAfterWhatItHas(t *testing.T) {
	got := gapsOf(t, bucket(t), "name = \"a\"\nzebra = 1\napple = 2\nyard {\n}\nbarn {\n}\nyard {\n}", "")
	var unknown []string
	for _, gap := range got {
		if gap.Kind == coverage.Unknown {
			unknown = append(unknown, gap.Path)
		}
	}
	if !slices.Equal(unknown, []string{"apple", "zebra", "barn", "yard"}) || got[len(got)-1].Path != "yard" {
		t.Errorf("%+v", got)
	}
}

func TestADeprecatedArgumentOrBlockStillSetIsFoundAndLookedInto(t *testing.T) {
	got := gapsOf(t, bucket(t), "acl = \"private\"\ngrant {\n}", "")
	for _, want := range []coverage.Gap{{Kind: coverage.Deprecated, Path: "acl"}, {Kind: coverage.Deprecated, Path: "grant"}, {Kind: coverage.Missing, Path: "grant.to"}} {
		if !slices.Contains(got, want) {
			t.Errorf("no %+v in %+v", want, got)
		}
	}
}

func TestTheArgumentsOfTimeoutsAreTheModulesOwnChoiceAndAPathStartsWithThePrefix(t *testing.T) {
	got := gapsOf(t, bucket(t), "timeouts {\n  update = 1\n}", "outer.")
	for _, gap := range got {
		if gap.Path == "outer.timeouts" || gap.Path == "outer.timeouts.update" {
			t.Errorf("%+v", gap)
		}
	}
	if got[1] != (coverage.Gap{Kind: coverage.Missing, Path: "outer.name"}) {
		t.Errorf("%+v", got)
	}
}

func TestADynamicBlockWithoutItsNameIsNotABlockTheProviderHas(t *testing.T) {
	got := gapsOf(t, bucket(t), "dynamic {\n  for_each = []\n}", "")
	if !slices.Contains(got, coverage.Gap{Kind: coverage.Unknown, Path: "dynamic"}) {
		t.Errorf("%+v", got)
	}
}

func TestASchemaWithNoArgumentsOrBlocksFindsOnlyWhatIsSet(t *testing.T) {
	got := gapsOf(t, fields.Object{}, "name = 1\nlogging {\n}", "")
	if !slices.Equal(got, []coverage.Gap{{Kind: coverage.Unknown, Path: "name"}, {Kind: coverage.Unknown, Path: "logging"}}) {
		t.Errorf("%+v", got)
	}
	computed := fields.Object{"attributes": map[string]any{"arn": map[string]any{"computed": true}}}
	if got := gapsOf(t, computed, "arn = 1", ""); len(got) != 0 {
		t.Errorf("%+v", got)
	}
}
