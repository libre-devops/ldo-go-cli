package securityincidents

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/snowfake"
)

func TestAPlanHasEveryFieldAsStoredAndAsShown(t *testing.T) {
	_, sir, _ := installed(t)
	planned, err := Read(ctx, sir, Asked{"  Phishing   email  ", []Given{
		{"subcategory", "Spear phishing"}, {"category", "phishing"}, {"severity", "High"},
		{"assignment_group", "Security Incident Response"}, {"assigned_to", "ana"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"short_description": "Phishing email", "category": "Phishing", "severity": "1",
		"assignment_group": snowfake.GroupID, "assigned_to": snowfake.UserID, "subcategory": "35"}
	if !reflect.DeepEqual(planned.Body, want) || planned.Existing != nil {
		t.Error(planned.Body)
	}
	var shown []string
	for _, change := range planned.Changes {
		if change.Before != nil {
			t.Error(change)
		}
		shown = append(shown, change.Field+"="+change.After.(string))
	}
	// The category is read before the subcategory that depends on it.
	if got := strings.Join(shown, "|"); got != "short_description=Phishing email|category=Phishing|severity=1 - High|"+
		"assignment_group=Security Incident Response|assigned_to=Ana Analyst|subcategory=Spear phishing" {
		t.Error(got)
	}
}

func TestAnOpenOneWithTheShortDescriptionAlreadyIsLeftAlone(t *testing.T) {
	_, sir, _ := installed(t)
	planned, err := Read(ctx, sir, Asked{"Port scan from the internet", []Given{{"severity", "Low"}}})
	if err != nil || planned.Existing == nil || planned.Existing.Number != "SIR0010001" || len(planned.Changes) != 0 || planned.Body != nil {
		t.Error(planned, err)
	}
}

func TestAValueThatCannotBeUsedStopsThePlan(t *testing.T) {
	for _, test := range []struct {
		values []Given
		said   string
	}{
		{[]Given{{"short_description", "x"}}, "as the first argument"},
		{[]Given{{"severty", "High"}}, "no field 'severty'"},
		{[]Given{{"Severity!", "High"}}, "no field 'Severity!'"},
		{[]Given{{"severity", "High"}, {"severity", "Low"}}, "severity is given twice"},
		{[]Given{{"subcategory", "35"}}, "subcategory depends on category: set category too"},
		{[]Given{{"confidence_score", "5"}}, "read only"},
		{[]Given{{"assignment_group", "Security Incident Response"}, {"assigned_to", "bob"}}, "Bob Builder is not a member of Security Incident Response"},
	} {
		fake, sir, _ := installed(t)
		if _, err := Read(ctx, sir, Asked{"Phishing email", test.values}); !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), test.said) {
			t.Errorf("%s: %v", test.said, err)
		}
		if len(fake.Inserted()) != 0 {
			t.Error("something was sent")
		}
	}
}

func TestAPersonAloneOrAGroupAloneNeedsNoMembership(t *testing.T) {
	_, sir, _ := installed(t)
	if planned, err := Read(ctx, sir, Asked{"a", []Given{{"assigned_to", "bob"}}}); err != nil || planned.Body["assigned_to"] != snowfake.BobID {
		t.Error(planned, err)
	}
	if planned, err := Read(ctx, sir, Asked{"b", []Given{{"assignment_group", "Network"}}}); err != nil || planned.Body["assignment_group"] != snowfake.OtherGroupID {
		t.Error(planned, err)
	}
}

func TestTheShortDescriptionIsNeededAndNoLongerThanTheFieldTakes(t *testing.T) {
	for text, said := range map[string]string{
		"   ":                    "a security incident needs a short description",
		strings.Repeat("x", 161): "the short description has 161 characters; it takes 160 at most",
	} {
		_, sir, _ := installed(t)
		if _, err := Read(ctx, sir, Asked{ShortDescription: text}); !errs.Is(err, errs.Input) || err.Error() != said {
			t.Error(err)
		}
	}
	_, sir, _ := installed(t)
	if _, err := Read(ctx, sir, Asked{ShortDescription: strings.Repeat("\u00e9", 160)}); err != nil {
		t.Error("characters were counted as bytes:", err)
	}
}

func TestAShortDescriptionWithoutADictionaryRowHasNoLimit(t *testing.T) {
	fake, sir, _ := installed(t)
	var rows []snowfake.Row
	for _, row := range fake.Tables["sys_dictionary"] {
		if row["element"] != "short_description" {
			rows = append(rows, row)
		}
	}
	fake.Tables["sys_dictionary"] = rows
	long := strings.Repeat("x", 300)
	if planned, err := Read(ctx, sir, Asked{ShortDescription: long}); err != nil || planned.ShortDescription != long {
		t.Error(planned, err)
	}
}

func TestWhatIsNeededButCannotBeReadStopsThePlan(t *testing.T) {
	for _, table := range []string{"sys_dictionary", "sys_user_grmember", Table} {
		fake, sir, _ := installed(t)
		fake.Denied[table] = true
		values := []Given{{"assignment_group", "Security Incident Response"}, {"assigned_to", "ana"}}
		if _, err := Read(ctx, sir, Asked{"Phishing email", values}); !errs.Is(err, errs.API) {
			t.Errorf("%s: %v", table, err)
		}
	}
}

func TestWithoutWriteNothingIsMade(t *testing.T) {
	fake, sir, _ := installed(t)
	planned, _ := Read(ctx, sir, Asked{ShortDescription: "Phishing email"})
	outcome, made, stopped, err := CarryOut(ctx, sir, planned, false)
	if outcome.Result != changes.ToChange || made != nil || stopped != nil || err != nil || len(fake.Inserted()) != 0 {
		t.Error(outcome, made, stopped, err)
	}
}

func TestWithWriteItIsMadeOnce(t *testing.T) {
	fake, sir, _ := installed(t)
	planned, _ := Read(ctx, sir, Asked{ShortDescription: "Phishing email"})
	outcome, made, stopped, err := CarryOut(ctx, sir, planned, true)
	if outcome.Result != changes.Changed || made == nil || made.Number != "SIR0010003" || stopped != nil || err != nil {
		t.Fatal(outcome, made, stopped, err)
	}
	if sent := fake.Inserted(); len(sent) != 1 || !reflect.DeepEqual(sent[0], snowfake.Row{"short_description": "Phishing email"}) {
		t.Error(sent)
	}
	again, err := Read(ctx, sir, Asked{ShortDescription: "Phishing email"})
	if err != nil || again.Existing == nil || again.Existing.Number != "SIR0010003" {
		t.Fatal(again, err)
	}
	outcome, made, _, err = CarryOut(ctx, sir, again, true)
	if outcome.Result != changes.AsAsked || made != nil || err != nil || len(fake.Inserted()) != 1 {
		t.Error(outcome, made, err)
	}
}

func TestARefusedInsertIsFailedWithItsError(t *testing.T) {
	fake, sir, _ := installed(t)
	fake.AbortInserts = "Group change validation"
	planned, _ := Read(ctx, sir, Asked{ShortDescription: "Phishing email"})
	outcome, made, stopped, err := CarryOut(ctx, sir, planned, true)
	if outcome.Result != changes.Failed || made != nil || err != nil || stopped == nil || !strings.Contains(stopped.Error(), "Group change validation") {
		t.Error(outcome, made, stopped, err)
	}
}

// The create may have been taken when no answer came, so it is sent once and no more.
func TestARaiseThatTimesOutIsNotSentAgain(t *testing.T) {
	fake := snowfake.New().AddSecurityIncidents()
	sent := 0
	sir, _ := client(t, func(request *http.Request) httpfake.Reply {
		if request.Method == http.MethodPost {
			sent++
			return httpfake.Reply{Err: context.DeadlineExceeded}
		}
		return fake.Handler(request)
	})
	planned, err := Read(ctx, sir, Asked{ShortDescription: "Phishing email"})
	if err != nil {
		t.Fatal(err)
	}
	outcome, made, stopped, err := CarryOut(ctx, sir, planned, true)
	if sent != 1 || outcome.Result != changes.Failed || made != nil || err != nil || stopped == nil || !strings.Contains(stopped.Hint, "look before repeating it") {
		t.Error(sent, outcome, stopped, err)
	}
}

func TestAMisspeltFieldIsAnsweredWithTheNearestOne(t *testing.T) {
	_, sir, _ := installed(t)
	for name, want := range map[string]string{
		"severty":  "did you mean 'severity'? 'ldo-go snow sir fields' lists them, with what each takes",
		"zzzzzzzz": "'ldo-go snow sir fields' lists them, with what each takes",
	} {
		if _, err := Read(ctx, sir, Asked{"Phishing email", []Given{{name, "High"}}}); errs.HintOf(err) != want {
			t.Error(errs.HintOf(err))
		}
	}
}
