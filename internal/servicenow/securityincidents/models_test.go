package securityincidents

import (
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/servicenow"
)

// dictionary is a field from a sys_dictionary row, with overrides.
func dictionary(overrides servicenow.Record) Field {
	record := servicenow.Record{"name": "task", "element": "state", "column_label": "State", "internal_type": "integer",
		"max_length": "40", "choice": "3"}
	for key, value := range overrides {
		record[key] = value
	}
	return FieldFrom(record)
}

func TestAFieldIsReadFromItsDictionaryRow(t *testing.T) {
	want := Field{Name: "state", Label: "State", Kind: "integer", Table: "task", Mandatory: true, MaxLength: 40, Default: "1", Choice: "3"}
	if one := dictionary(servicenow.Record{"reference": "", "mandatory": "true", "default_value": "1"}); !reflect.DeepEqual(one, want) {
		t.Errorf("%+v", one)
	}
	for _, length := range []string{"", "0", "-1", "long"} {
		if one := dictionary(servicenow.Record{"max_length": length}); one.MaxLength != 0 {
			t.Errorf("%q: %d", length, one.MaxLength)
		}
	}
	if one := dictionary(servicenow.Record{"choice": ""}); one.Choice != "0" {
		t.Error(one.Choice)
	}
}

func TestOnlyTextNamesAField(t *testing.T) {
	for _, element := range []any{nil, true, 7.0, []any{"state"}, map[string]any{"value": "it's"}} {
		row := servicenow.Record{"name": Table, "element": element}
		if one := FieldFrom(row); one.Name != "" {
			t.Errorf("%v: %q", element, one.Name)
		}
		if found := nearestFields([]servicenow.Record{row}, []string{Table}); len(found) != 0 {
			t.Errorf("%v: %v", element, found)
		}
	}
}

func TestSystemFieldsAndReadOnlyOnesCannotBeSet(t *testing.T) {
	for name, settable := range map[string]bool{"state": true, "sys_created_on": false, "sys_id": false, "number": false} {
		one := dictionary(servicenow.Record{"element": name})
		if one.Settable() != settable || one.System() == settable {
			t.Errorf("%s: settable %v, system %v", name, one.Settable(), one.System())
		}
	}
	if dictionary(servicenow.Record{"read_only": "true"}).Settable() {
		t.Error("a read only field can be set")
	}
}

func TestAnOverrideChangesTheDefaultAndWhetherItIsReadOnlyOrMandatory(t *testing.T) {
	one := dictionary(servicenow.Record{"default_value": "1"})
	changed := one.Overridden(servicenow.Record{"default_value": "10", "default_value_override": "true", "read_only": "true",
		"read_only_override": "true", "mandatory": "true", "mandatory_override": "true"})
	if changed.Default != "10" || !changed.ReadOnly || !changed.Mandatory {
		t.Errorf("%+v", changed)
	}
	// Values without their override flag are not applied.
	if same := one.Overridden(servicenow.Record{"default_value": "10", "read_only": "true"}); !reflect.DeepEqual(same, one) {
		t.Errorf("%+v", same)
	}
}

func TestChoicesAreOrderedAndSayHowTheyAreOffered(t *testing.T) {
	one := dictionary(nil).WithChoices([]Choice{{Value: "2", Label: "Two", Sequence: 2}, {Value: "1", Label: "One", Sequence: 1},
		{Value: "x", Label: "X", DependsOn: "a"}})
	var values []string
	for _, choice := range one.Choices {
		values = append(values, choice.Value)
	}
	if strings.Join(values, ",") != "1,2,x" || one.ChoiceKind() != "dropdown" || one.FreeText() {
		t.Error(values, one.ChoiceKind(), one.FreeText())
	}
	single := []Choice{{Value: "a", Label: "A"}}
	if !dictionary(servicenow.Record{"choice": "2"}).WithChoices(single).FreeText() {
		t.Error("suggestions take only themselves")
	}
	if kind := dictionary(nil).ChoiceKind(); kind != "" {
		t.Error(kind)
	}
	if kind := dictionary(servicenow.Record{"choice": "7"}).WithChoices(single).ChoiceKind(); kind != "dropdown" {
		t.Error(kind)
	}
}

func TestAChoiceWithAnOddSequenceSortsFirst(t *testing.T) {
	for sequence, want := range map[string]float64{"n/a": 0, "": 0, "3": 3} {
		if one := ChoiceFrom(servicenow.Record{"value": "1", "label": "One", "sequence": sequence}); one.Sequence != want {
			t.Errorf("%q: %v", sequence, one.Sequence)
		}
	}
}

func TestAFieldAsJSONNamesItsChoices(t *testing.T) {
	record := dictionary(nil).WithChoices([]Choice{{Value: "35", Label: "Spear phishing", DependsOn: "Phishing"}}).Record()
	want := []any{map[string]any{"value": "35", "label": "Spear phishing", "depends_on": "Phishing"}}
	if !reflect.DeepEqual(record["choices"], want) || record["reference"] != nil || record["default"] != nil || record["settable"] != true ||
		record["max_length"] != 40 {
		t.Error(record)
	}
	if bare := dictionary(servicenow.Record{"max_length": ""}).Record(); bare["max_length"] != nil || bare["choice_kind"] != nil ||
		len(bare["choices"].([]any)) != 0 {
		t.Error(bare)
	}
}

func TestASecurityIncidentAsJSON(t *testing.T) {
	record := SecurityIncidentFrom(servicenow.Record{"sys_id": strings.Repeat("a", 32), "number": "SIR0010001", "active": "true", "assigned_to": ""}).Record()
	if record["number"] != "SIR0010001" || record["active"] != true || record["assigned_to"] != nil || record["category"] != "" {
		t.Error(record)
	}
}

func TestReadingTakesFewerRolesThanRaising(t *testing.T) {
	for roles, want := range map[string][2]bool{"sn_si.read": {true, false}, "sn_si.analyst": {true, true}, "admin": {true, true}, "itil": {false, false}} {
		held := []string{roles}
		if Requirements[0].MetBy(held) != want[0] || Requirements[1].MetBy(held) != want[1] {
			t.Error(roles)
		}
	}
}
