// Package securityincidents is Security Incident Response's security incidents: their
// fields and choices as the instance defines them, the incidents themselves, and raising
// one.
//
// A field's definition is spread over the tables sn_si_incident extends (sm_order, then
// task): each is defined once, on the table that adds it, and the security incident table
// may override its default, whether it is read only, or its choices. Field is the result of
// all that, as a security incident sees it.
package securityincidents

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/servicenow"
)

// Requirements are Security Incident Response's own roles. Reading the field dictionary
// takes admin, or a role its access controls let read sys_dictionary, on a default
// instance.
var Requirements = []servicenow.RoleRequirement{
	{Feature: "read security incidents", AnyOf: []string{"sn_si.read", "sn_si.analyst", "sn_si.manager", "sn_si.admin"}},
	{Feature: "raise security incidents", AnyOf: []string{"sn_si.analyst", "sn_si.manager", "sn_si.admin"}},
}

// suggestions is sys_dictionary's choice column for choices that are only suggestions, and
// noChoice for none; choiceKinds has them all, in words.
const (
	noChoice    = "0"
	suggestions = "2"
)

var choiceKinds = map[string]string{noChoice: "", "1": "dropdown with none", suggestions: "suggestions", "3": "dropdown"}

// isTrue is a flag as the Table API has it: the text true, whatever its case.
func isTrue(record servicenow.Record, key string) bool {
	return util.ASCIILower(util.PythonStrip(fields.Text(record, key))) == "true"
}

// Choice is one choice a field offers: the value stored, the label shown, and the value of
// the field it depends on (a subcategory's category), when it depends on one.
type Choice struct {
	Value     string
	Label     string
	DependsOn string
	Sequence  float64
}

var choiceFields = []string{"name", "element", "value", "label", "sequence", "dependent_value"}

// ChoiceFrom is a choice as sys_choice has it. One with no number for its place comes first.
func ChoiceFrom(record servicenow.Record) Choice {
	sequence, err := strconv.ParseFloat(fields.Text(record, "sequence"), 64)
	if err != nil {
		sequence = 0
	}
	return Choice{Value: fields.Text(record, "value"), Label: fields.Text(record, "label"),
		DependsOn: fields.Text(record, "dependent_value"), Sequence: sequence}
}

// Field is a field of a security incident: its name and label, its type, the table that
// defines it, and what it takes.
//
// Reference is the table a reference field (or a list of them) points into. Choice is
// sys_dictionary's choice kind (see choiceKinds), and Choices the choices themselves.
// ReadOnly is as the dictionary has it, which a form's UI policies can add to but the API
// does not. MaxLength is 0 when the dictionary gives none.
type Field struct {
	Name      string
	Label     string
	Kind      string
	Table     string
	Reference string
	Mandatory bool
	ReadOnly  bool
	MaxLength int
	Default   string
	Choice    string
	Choices   []Choice
}

var dictionaryFields = []string{"name", "element", "column_label", "internal_type", "reference", "mandatory", "read_only",
	"max_length", "default_value", "choice"}

// FieldFrom is a field as sys_dictionary defines it, without its choices or overrides. Its
// name is text or empty: a hint puts it in a command, so anything else is no name.
func FieldFrom(record servicenow.Record) Field {
	name, _ := record["element"].(string)
	length, err := strconv.Atoi(fields.Text(record, "max_length"))
	if err != nil || length < 0 {
		length = 0
	}
	return Field{
		Name: name, Label: fields.Text(record, "column_label"),
		Kind: fields.Text(record, "internal_type"), Table: fields.Text(record, "name"),
		Reference: fields.Text(record, "reference"), Mandatory: isTrue(record, "mandatory"), ReadOnly: isTrue(record, "read_only"),
		MaxLength: length, Default: fields.Text(record, "default_value"), Choice: cmp.Or(fields.Text(record, "choice"), noChoice),
	}
}

// System reports whether the instance fills the field in itself (sys_id, number,
// sys_created_on and the like).
func (f Field) System() bool {
	return strings.HasPrefix(f.Name, "sys_") || f.Name == "number"
}

// Settable reports whether a new security incident may be given a value for the field.
func (f Field) Settable() bool { return !f.ReadOnly && !f.System() }

// ChoiceKind is how the field offers its choices, in words; empty when it offers none.
func (f Field) ChoiceKind() string {
	if len(f.Choices) == 0 {
		return ""
	}
	if kind, known := choiceKinds[f.Choice]; known {
		return kind
	}
	return "dropdown"
}

// FreeText reports whether any value goes, its choices being only suggestions (or there
// being none).
func (f Field) FreeText() bool {
	return len(f.Choices) == 0 || f.Choice == noChoice || f.Choice == suggestions
}

// Overridden is the field with a sys_dictionary_override row's changes for one table.
func (f Field) Overridden(override servicenow.Record) Field {
	if isTrue(override, "default_value_override") {
		f.Default = fields.Text(override, "default_value")
	}
	if isTrue(override, "read_only_override") {
		f.ReadOnly = isTrue(override, "read_only")
	}
	if isTrue(override, "mandatory_override") {
		f.Mandatory = isTrue(override, "mandatory")
	}
	return f
}

// WithChoices is the field offering choices, in their order.
func (f Field) WithChoices(choices []Choice) Field {
	f.Choices = slices.Clone(choices)
	slices.SortStableFunc(f.Choices, func(first, second Choice) int {
		return cmp.Or(cmp.Compare(first.DependsOn, second.DependsOn), cmp.Compare(first.Sequence, second.Sequence))
	})
	return f
}

// Record is the field as -o json writes it.
func (f Field) Record() map[string]any {
	choices := []any{}
	for _, one := range f.Choices {
		choices = append(choices, map[string]any{"value": one.Value, "label": one.Label, "depends_on": orNil(one.DependsOn)})
	}
	var longest any
	if f.MaxLength > 0 {
		longest = f.MaxLength
	}
	return map[string]any{
		"name": f.Name, "label": f.Label, "type": f.Kind, "table": f.Table, "reference": orNil(f.Reference), "mandatory": f.Mandatory,
		"read_only": f.ReadOnly, "settable": f.Settable(), "max_length": longest, "default": orNil(f.Default),
		"choice_kind": orNil(f.ChoiceKind()), "choices": choices,
	}
}

// orNil is text, or nil for none, so that JSON has null rather than "".
func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// SecurityIncident is a security incident (sn_si_incident), with its fields as people read
// them: a state's label, a group's name.
type SecurityIncident struct {
	SysID            string
	Number           string
	ShortDescription string
	State            string
	Severity         string
	Priority         string
	Risk             string
	Category         string
	Subcategory      string
	AssignmentGroup  string
	AssignedTo       string
	OpenedAt         string
	Active           bool
}

var incidentFields = []string{"sys_id", "number", "short_description", "state", "severity", "priority", "risk", "category",
	"subcategory", "assignment_group", "assigned_to", "opened_at", "active"}

// SecurityIncidentFrom is a security incident as the Table API returns it with display
// values.
func SecurityIncidentFrom(record servicenow.Record) SecurityIncident {
	return SecurityIncident{
		SysID: fields.Text(record, "sys_id"), Number: fields.Text(record, "number"),
		ShortDescription: fields.Text(record, "short_description"), State: fields.Text(record, "state"),
		Severity: fields.Text(record, "severity"), Priority: fields.Text(record, "priority"), Risk: fields.Text(record, "risk"),
		Category: fields.Text(record, "category"), Subcategory: fields.Text(record, "subcategory"),
		AssignmentGroup: fields.Text(record, "assignment_group"), AssignedTo: fields.Text(record, "assigned_to"),
		OpenedAt: fields.Text(record, "opened_at"), Active: isTrue(record, "active"),
	}
}

// Record is the security incident as -o json writes it.
func (s SecurityIncident) Record() map[string]any {
	return map[string]any{
		"sys_id": s.SysID, "number": s.Number, "short_description": s.ShortDescription, "state": s.State, "severity": s.Severity,
		"priority": s.Priority, "risk": s.Risk, "category": s.Category, "subcategory": s.Subcategory,
		"assignment_group": orNil(s.AssignmentGroup), "assigned_to": orNil(s.AssignedTo), "opened_at": s.OpenedAt, "active": s.Active,
	}
}
