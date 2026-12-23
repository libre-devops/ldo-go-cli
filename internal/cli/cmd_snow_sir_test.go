package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/snowfake"
)

// sirHarness is a harness on an instance with Security Incident Response.
func sirHarness(t *testing.T) (*harness, *snowfake.Fake) {
	t.Helper()
	instance := snowfake.New().AddSecurityIncidents()
	return snowHarness(t, instance, snowBasic), instance
}

// records are the JSON records a command writes.
func (h *harness) records(args ...string) []map[string]any {
	h.t.Helper()
	var found []map[string]any
	if err := json.Unmarshal([]byte(h.ok(append(args, "-o", "json")...)), &found); err != nil {
		h.t.Fatal(err)
	}
	return found
}

// valuesOf is one key of each record, as text.
func valuesOf(records []map[string]any, key string) string {
	values := make([]string, len(records))
	for index, record := range records {
		values[index], _ = record[key].(string)
	}
	return strings.Join(values, ",")
}

// lineOf is the line of text that starts with start.
func lineOf(t *testing.T, text, start string) string {
	t.Helper()
	for _, one := range strings.Split(text, "\n") {
		if strings.HasPrefix(one, start) {
			return one
		}
	}
	t.Fatalf("no line starts %q in:\n%s", start, text)
	return ""
}

func TestSIRFieldsListsEachFieldWithWhatItTakes(t *testing.T) {
	h, instance := sirHarness(t)
	instance.Tables["sys_dictionary"] = append(instance.Tables["sys_dictionary"], snowfake.Row{"name": "sn_si_incident", "element": "notes",
		"column_label": "Notes", "internal_type": "string", "active": "true", "default_value": strings.Repeat("\u00e9", 50)})
	out := h.ok("snow", "sir", "fields")
	contains(t, lineOf(t, out, "severity "), "sn_si_incident", "3 (dropdown)", "yes")
	contains(t, lineOf(t, out, "opened_by"), "(script)", "sys_user")
	contains(t, lineOf(t, out, "number"), "no")
	if notes := lineOf(t, out, "notes"); strings.Count(notes, "\u00e9") != 40 {
		t.Error(notes)
	}
	contains(t, h.err.String(), "26 field(s)")
}

func TestSIRFieldsSearchesAndKeepsToTheSettableOnes(t *testing.T) {
	h, _ := sirHarness(t)
	for _, search := range []string{"impact", "Information I"} {
		if got := valuesOf(h.records("snow", "sir", "fields", search), "name"); got != "information_impact" {
			t.Errorf("%s: %s", search, got)
		}
	}
	names := "," + valuesOf(h.records("snow", "sir", "fields", "--settable"), "name") + ","
	if strings.Contains(names, ",confidence_score,") || strings.Contains(names, ",number,") || !strings.Contains(names, ",severity,") {
		t.Error(names)
	}
	if got := h.records("snow", "sir", "fields", "nothing like it"); len(got) != 0 {
		t.Error(got)
	}
}

func TestSIRChoicesListsEveryFieldWithChoicesOrOne(t *testing.T) {
	h, _ := sirHarness(t)
	contains(t, h.ok("snow", "sir", "choices"), "Spear phishing", "Integrity Loss")
	one := h.records("snow", "sir", "choices", "severity")
	if want := (map[string]any{"field": "severity", "value": "1", "label": "1 - High", "depends_on": nil}); !reflect.DeepEqual(one[0], want) || len(one) != 3 {
		t.Error(one)
	}
	if got := h.records("snow", "sir", "choices", "subcategory"); got[0]["depends_on"] != "Phishing" {
		t.Error(got)
	}
	contains(t, h.err.String(), "4 choice(s)")
}

func TestSIRChoicesOfAFieldWithoutAnyIsRefusedWithTheNearest(t *testing.T) {
	h, _ := sirHarness(t)
	contains(t, h.fails(1, "snow", "sir", "choices", "severty"), "a security incident has no field 'severty' with choices",
		"did you mean 'severity'? 'ldo-go snow sir choices' lists every field that has some")
	contains(t, h.fails(1, "snow", "sir", "choices", "number"), "no field 'number' with choices", "hint: 'ldo-go snow sir choices' lists")
}

func TestSIRListShowsTheOpenOnesOrAll(t *testing.T) {
	h, _ := sirHarness(t)
	out := h.ok("snow", "sir", "list")
	contains(t, out, "SIR0010001", "Port scan from the internet")
	if strings.Contains(out, "SIR0010002") {
		t.Error(out)
	}
	contains(t, h.err.String(), "1 security incident(s)")
	every := h.records("snow", "sir", "list", "--all")
	if valuesOf(every, "number") != "SIR0010001,SIR0010002" || every[1]["active"] != false {
		t.Error(every)
	}
	if got := valuesOf(h.records("snow", "sir", "list", "--all", "-q", "number=SIR0010002"), "number"); got != "SIR0010002" {
		t.Error(got)
	}
	if got := h.records("snow", "sir", "list", "--mine"); len(got) != 0 {
		t.Error(got)
	}
}

func TestSIRListSaysWhenTheLimitStoppedIt(t *testing.T) {
	h, _ := sirHarness(t)
	h.ok("snow", "sir", "list", "--all", "--limit", "1")
	contains(t, h.err.String(), "there may be more: --limit 1 stopped the list")
	contains(t, h.fails(2, "snow", "sir", "list", "--limit", "0"), "invalid value for --limit: 0 is not in the range x>=1")
}

func TestSIRWithoutTheApplicationSaysItIsNotInstalled(t *testing.T) {
	h := snowHarness(t, snowfake.New(), snowBasic)
	contains(t, h.fails(1, "snow", "sir", "fields"), "this instance has no sn_si_incident table", "Security Incident Response is not installed")
}

func TestSIRNeedsAProfile(t *testing.T) {
	h := newHarness(t, nil)
	for _, args := range [][]string{{"fields"}, {"choices"}, {"list"}, {"raise", "Phishing email"}} {
		contains(t, h.fails(1, append([]string{"snow", "sir"}, args...)...), "no ServiceNow profile selected")
	}
}

func TestSIRRaiseWithoutWriteSaysWhatItWouldRaiseAndSendsNothing(t *testing.T) {
	h, instance := sirHarness(t)
	h.fails(3, "snow", "sir", "raise", "Phishing email", "-d", "Reported by finance", "-s", "category=Phishing", "-s", "severity=High",
		"--set", "assignment_group=Security Incident Response")
	contains(t, h.out.String(), "(new)", "1 - High", "Reported by finance", "Security Incident Response", "to change")
	contains(t, h.err.String(), "1 security incident(s) to change, 0 as asked already (--write makes the changes)")
	if sent := instance.Inserted(); len(sent) != 0 {
		t.Error(sent)
	}
}

func TestSIRRaiseWithWriteRaisesItOnceAndSaysWhere(t *testing.T) {
	h, instance := sirHarness(t)
	contains(t, h.ok("snow", "sir", "raise", "Phishing email", "-s", "severity=1", "--write"), "SIR0010003", "changed")
	contains(t, h.err.String(), "raised SIR0010003: "+snowfake.Instance+"/sn_si_incident.do?sys_id=")
	if sent := instance.Inserted(); len(sent) != 1 || !reflect.DeepEqual(sent[0], snowfake.Row{"short_description": "Phishing email", "severity": "1"}) {
		t.Error(sent)
	}
	again := h.records("snow", "sir", "raise", "Phishing email", "--write")
	if again[0]["result"] != "as asked already" || again[0]["number"] != "SIR0010003" {
		t.Error(again)
	}
	contains(t, h.err.String(), "SIR0010003 is open with that short description already: "+snowfake.Instance+"/sn_si_incident.do?sys_id=")
	if len(instance.Inserted()) != 1 {
		t.Error("a second one was raised")
	}
}

func TestSIRRaiseTakesFieldsAsFieldEqualsValue(t *testing.T) {
	h, instance := sirHarness(t)
	for _, value := range []string{"severity", "=High", " =High"} {
		contains(t, h.fails(2, "snow", "sir", "raise", "Phishing email", "--set", value, "--write"),
			"invalid value for --set: give it as FIELD=VALUE, not '"+value+"'")
	}
	h.fails(2, "snow", "sir", "raise")
	contains(t, h.fails(1, "snow", "sir", "raise", "Phishing email", "-d", "one", "-s", "description=two", "--write"), "description is given twice")
	// A value may hold an equals sign, and an empty one is sent as it is.
	h.ok("snow", "sir", "raise", "Phishing email", "-s", "description=a=b", "-s", "source_ip=", "--write")
	if sent := instance.Inserted(); len(sent) != 1 || sent[0]["description"] != "a=b" || sent[0]["source_ip"] != "" {
		t.Error(sent)
	}
}

func TestSIRRaiseRefusedByABusinessRuleFailsAndNamesIt(t *testing.T) {
	h, instance := sirHarness(t)
	instance.AbortInserts = "Group change validation"
	contains(t, h.fails(1, "snow", "sir", "raise", "Phishing email", "--write"), "Group change validation", "a business rule on the instance refused it")
	contains(t, h.out.String(), "failed")
}
