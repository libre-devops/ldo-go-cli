package securityincidents

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

var (
	severity = Field{Name: "severity", Label: "Severity", Kind: "integer", Table: Table, Choice: "3"}.WithChoices([]Choice{
		{Value: "1", Label: "1 - High"}, {Value: "2", Label: "2 - Medium"}, {Value: "3", Label: "3 - Low"}})
	subcategory = Field{Name: "subcategory", Label: "Subcategory", Kind: "string", Table: "sm_order", Choice: "1"}.WithChoices([]Choice{
		{Value: "35", Label: "Spear phishing", DependsOn: "Phishing"},
		{Value: "35", Label: "Unauthorized monitoring", DependsOn: "Reconnaissance activity"},
		{Value: "36", Label: "Monitoring", DependsOn: "Reconnaissance activity"},
		{Value: "37", Label: "monitoring", DependsOn: "Policy violation"}})
)

// upperCase finds a reference by turning its name upper case, as a stand-in for the
// instance.
type upperCase struct{ asked []string }

func (u *upperCase) Reference(_ context.Context, table, text string) (id, shown string, err error) {
	u.asked = append(u.asked, table+" "+text)
	return strings.ToUpper(text), fmt.Sprintf("%s (%s)", text, table), nil
}

// refusing finds nothing.
type refusing struct{}

func (refusing) Reference(context.Context, string, string) (id, shown string, err error) {
	return "", "", errs.NotFoundf("nobody")
}

func TestAChoiceIsFoundByValueLabelOrBareLabel(t *testing.T) {
	for _, text := range []string{"1", "1 - High", "1 - high", "High", "HIGH"} {
		if value, label, err := Choose(severity, text, ""); err != nil || value != "1" || label != "1 - High" {
			t.Error(text, value, label, err)
		}
	}
}

func TestAChoiceTheFieldHasNotGotIsRefusedWithWhatItHas(t *testing.T) {
	_, _, err := Choose(severity, "Hgh", "")
	if !errs.Is(err, errs.Input) || err.Error() != "severity has no choice 'Hgh'" ||
		errs.HintOf(err) != "it takes 1 - High, 2 - Medium, 3 - Low ('ldo-go snow sir choices severity' lists them)" {
		t.Error(err, errs.HintOf(err))
	}
	if _, _, err := Choose(severity, "1 - Hihg", ""); !strings.HasPrefix(errs.HintOf(err), "did you mean '1 - High'? it takes ") {
		t.Error(errs.HintOf(err))
	}
}

func TestALongListOfChoicesIsCutShortInTheHint(t *testing.T) {
	var many []Choice
	for number := range 20 {
		many = append(many, Choice{Value: fmt.Sprint(number), Label: fmt.Sprintf("Choice %d", number)})
	}
	_, _, err := Choose(severity.WithChoices(many), "nothing like it", "")
	if hint := errs.HintOf(err); !strings.HasSuffix(hint, "Choice 11, ... ('ldo-go snow sir choices severity' lists them)") {
		t.Error(hint)
	}
}

func TestADependentChoiceIsReadWithinWhatItDependsOn(t *testing.T) {
	for _, test := range []struct{ text, dependsOn, label string }{
		{"35", "Reconnaissance activity", "Unauthorized monitoring"},
		{"Spear phishing", "Phishing", "Spear phishing"},
	} {
		if value, label, err := Choose(subcategory, test.text, test.dependsOn); err != nil || value != "35" || label != test.label {
			t.Error(value, label, err)
		}
	}
	if _, _, err := Choose(subcategory, "Port scanning", "Phishing"); !errs.Is(err, errs.Input) {
		t.Error(err)
	}
}

func TestTwoChoicesWithDifferentValuesAreAmbiguous(t *testing.T) {
	_, _, err := Choose(subcategory, "MONITORING", "")
	if !errs.Is(err, errs.Ambiguous) || err.Error() != "subcategory: 'MONITORING' could be any of monitoring (37), Monitoring (36)" {
		t.Error(err)
	}
}

func TestAFieldThatCannotBeSetIsRefused(t *testing.T) {
	for want, field := range map[string]Field{
		"number cannot be set: the instance fills it in": {Name: "number", Kind: "string", Table: "task"},
		"score cannot be set: it is read only":           {Name: "score", Kind: "decimal", Table: "x", ReadOnly: true},
	} {
		if _, _, err := Resolve(ctx, field, "1", &upperCase{}, ""); !errs.Is(err, errs.Input) || err.Error() != want {
			t.Error(err)
		}
	}
}

func TestAReferenceIsLookedUpAndAListOfThemEachOne(t *testing.T) {
	lookup := &upperCase{}
	group := Field{Name: "assignment_group", Kind: "reference", Table: "task", Reference: "sys_user_group"}
	if stored, shown, err := Resolve(ctx, group, "soc", lookup, ""); err != nil || stored != "SOC" || shown != "soc (sys_user_group)" {
		t.Error(stored, shown, err)
	}
	watchers := Field{Name: "watch_list", Kind: "glide_list", Table: "task", Reference: "sys_user"}
	if stored, shown, err := Resolve(ctx, watchers, "ana, bob,", lookup, ""); err != nil || stored != "ANA,BOB" || shown != "ana (sys_user), bob (sys_user)" {
		t.Error(stored, shown, err)
	}
	if got := strings.Join(lookup.asked[1:], ","); got != "sys_user ana,sys_user bob" {
		t.Error(got)
	}
	for _, field := range []Field{group, watchers} {
		if _, _, err := Resolve(ctx, field, "ana", refusing{}, ""); !errs.Is(err, errs.NotFound) {
			t.Error(err)
		}
	}
}

func TestAListOfChoicesAndAListOfPlainValues(t *testing.T) {
	impact := Field{Name: "information_impact", Kind: "glide_list", Choice: "1"}.WithChoices([]Choice{
		{Value: "privacy_breach", Label: "Privacy Breach"}, {Value: "integrity_loss", Label: "Integrity Loss"}})
	if stored, shown, err := Resolve(ctx, impact, "privacy breach,Integrity Loss", &upperCase{}, ""); err != nil ||
		stored != "privacy_breach,integrity_loss" || shown != "Privacy Breach, Integrity Loss" {
		t.Error(stored, shown, err)
	}
	if _, _, err := Resolve(ctx, impact, "privacy breach,none", &upperCase{}, ""); !errs.Is(err, errs.Input) {
		t.Error(err)
	}
	tags := Field{Name: "tags", Kind: "glide_list"}
	if stored, shown, err := Resolve(ctx, tags, "a,b", &upperCase{}, ""); err != nil || stored != "a,b" || shown != "a, b" {
		t.Error(stored, shown, err)
	}
	if _, _, err := Resolve(ctx, tags, " , ", &upperCase{}, ""); err == nil || err.Error() != "tags: give at least one, with commas between" {
		t.Error(err)
	}
}

func TestSuggestionsTakeAnyTextAndAChoiceFieldTakesItsChoices(t *testing.T) {
	short := Field{Name: "short_description", Kind: "string", Table: "task", Choice: "2"}.WithChoices([]Choice{
		{Value: "Reset my password", Label: "Reset my password"}})
	if stored, shown, err := Resolve(ctx, short, "Anything", &upperCase{}, ""); err != nil || stored != "Anything" || shown != "Anything" {
		t.Error(stored, shown, err)
	}
	if stored, shown, err := Resolve(ctx, severity, "Low", &upperCase{}, ""); err != nil || stored != "3" || shown != "3 - Low" {
		t.Error(stored, shown, err)
	}
}

func TestPlainValuesAreCheckedAgainstTheirType(t *testing.T) {
	for _, test := range []struct{ kind, text, stored string }{
		{"boolean", "Yes", "true"},
		{"boolean", "0", "false"},
		{"integer", " 42 ", "42"},
		{"decimal", "-1.5", "-1.5"},
		{"glide_date_time", "2026-12-20 09:30:00", "2026-12-20 09:30:00"},
		{"glide_date_time", "2026-12-20 09:30", "2026-12-20 09:30"},
		{"glide_date", "2026-12-20", "2026-12-20"},
		{"string", " kept as written ", " kept as written "},
		{"string", strings.Repeat("\u00e9", 100), strings.Repeat("\u00e9", 100)},
		{"journal_input", "line one\nline two", "line one\nline two"},
	} {
		if stored, _, err := Resolve(ctx, Field{Name: "f", Kind: test.kind, MaxLength: 100}, test.text, &upperCase{}, ""); err != nil || stored != test.stored {
			t.Errorf("%s %q: %q %v", test.kind, test.text, stored, err)
		}
	}
}

func TestAValueThatDoesNotFitItsTypeIsRefused(t *testing.T) {
	for _, test := range []struct{ kind, text, said string }{
		{"boolean", "maybe", "f takes true or false, not 'maybe'"},
		{"integer", "ten", "f takes a number, not 'ten'"},
		{"glide_date_time", "yesterday", "f takes a date, not 'yesterday'"},
		{"glide_date_time", "2026-12-20T09:30:00", "f takes a date, not '2026-12-20T09:30:00'"},
		{"string", strings.Repeat("x", 11), "f takes 10 characters at most; this has 11"},
	} {
		if _, _, err := Resolve(ctx, Field{Name: "f", Kind: test.kind, MaxLength: 10}, test.text, &upperCase{}, ""); !errs.Is(err, errs.Input) || err.Error() != test.said {
			t.Errorf("%s: %v", test.said, err)
		}
	}
}
