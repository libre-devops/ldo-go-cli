package changes

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// plan is the least a plan can be: a name, what would change, and why nothing can.
type plan struct {
	Plan
	name string
}

func changing(name string) plan {
	return plan{Plan{Changes: []Change{{"status", "open", "closed"}}}, name}
}

func same(name string) plan { return plan{name: name} }

// sender makes each plan's changes, refusing the ones named.
type sender struct {
	refused []string
	sent    []string
}

func (s *sender) send(planned plan) error {
	s.sent = append(s.sent, planned.name)
	if slices.Contains(s.refused, planned.name) {
		refusal := errs.APIf("no")
		refusal.Status = 403
		return refusal
	}
	return nil
}

func results(outcomes []Outcome[plan]) []string {
	var found []string
	for _, outcome := range outcomes {
		found = append(found, outcome.Result)
	}
	return found
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestNothingIsChangedWithoutWrite(t *testing.T) {
	send := &sender{}
	plans := []plan{changing("a"), same("b"), changing("c")}
	outcomes, stopped, err := CarryOut(plans, send.send, false, "things", MaxChanges)
	if err != nil || stopped != nil || len(send.sent) != 0 {
		t.Fatalf("sent %v, stopped %v, error %v", send.sent, stopped, err)
	}
	equal(t, results(outcomes), []string{"to change", "as asked already", "to change"})
	for index, outcome := range outcomes {
		if outcome.Plan.name != plans[index].name {
			t.Fatalf("outcome %d is for %q", index, outcome.Plan.name)
		}
	}
}

func TestWriteChangesWhatDiffersAndLeavesTheRest(t *testing.T) {
	send := &sender{}
	outcomes, stopped, err := CarryOut([]plan{changing("a"), same("b"), changing("c")}, send.send, true, "things", MaxChanges)
	if err != nil || stopped != nil {
		t.Fatalf("stopped %v, error %v", stopped, err)
	}
	equal(t, results(outcomes), []string{"changed", "as asked already", "changed"})
	equal(t, send.sent, []string{"a", "c"})
}

func TestAPlanWithAProblemSaysItAndIsNeverSent(t *testing.T) {
	send := &sender{}
	merged := plan{Plan{Problem: "merged into 9"}, "a"}
	outcomes, _, err := CarryOut([]plan{merged}, send.send, true, "things", MaxChanges)
	if err != nil || len(send.sent) != 0 {
		t.Fatalf("sent %v, error %v", send.sent, err)
	}
	equal(t, results(outcomes), []string{"merged into 9"})
}

func TestAfterAFailureTheRestAreNotAttempted(t *testing.T) {
	send := &sender{refused: []string{"b"}}
	plans := []plan{changing("a"), changing("b"), same("c"), changing("d")}
	outcomes, stopped, err := CarryOut(plans, send.send, true, "things", MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, results(outcomes), []string{"changed", "failed", "as asked already", "not attempted"})
	equal(t, send.sent, []string{"a", "b"})
	if stopped == nil || stopped.Status != 403 {
		t.Fatalf("stopped %v", stopped)
	}
}

func TestMoreThanTheLimitChangesNothingAtAll(t *testing.T) {
	send := &sender{}
	plans := []plan{changing("a"), changing("b"), same("c"), changing("d")}
	outcomes, stopped, err := CarryOut(plans, send.send, true, "things", 2)
	if !errs.Is(err, errs.Input) || err.Error() != "3 things would change, and the most in one run is 2" {
		t.Fatalf("error %v", err)
	}
	if errs.HintOf(err) != "run it without writing to see them, then raise the limit" {
		t.Fatalf("hint %q", errs.HintOf(err))
	}
	if outcomes != nil || stopped != nil || len(send.sent) != 0 {
		t.Fatalf("outcomes %v, stopped %v, sent %v", outcomes, stopped, send.sent)
	}
}

func TestTheLimitCountsOnlyWhatWouldChangeAndAllowsAsManyAsItSays(t *testing.T) {
	send := &sender{}
	plans := []plan{changing("a"), changing("b"), same("c"), same("d")}
	outcomes, _, err := CarryOut(plans, send.send, true, "things", 2)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, results(outcomes), []string{"changed", "changed", "as asked already", "as asked already"})
}

func TestADryRunPastTheLimitStillSaysWhatWouldChange(t *testing.T) {
	outcomes, _, err := CarryOut([]plan{changing("a"), changing("b")}, (&sender{}).send, false, "things", 1)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, results(outcomes), []string{"to change", "to change"})
}

func TestOneRunChangesTwentyAtMostUnlessTold(t *testing.T) {
	var plans []plan
	for number := range MaxChanges + 1 {
		plans = append(plans, changing(fmt.Sprint(number)))
	}
	_, _, err := CarryOut(plans, (&sender{}).send, true, "things", MaxChanges)
	if !errs.Is(err, errs.Input) || err.Error() != "21 things would change, and the most in one run is 20" {
		t.Fatalf("error %v", err)
	}
	outcomes, _, err := CarryOut(plans[:MaxChanges], (&sender{}).send, true, "things", MaxChanges)
	if err != nil || len(outcomes) != 20 {
		t.Fatalf("%d outcomes, error %v", len(outcomes), err)
	}
	for _, result := range results(outcomes) {
		if result != "changed" {
			t.Fatalf("result %q", result)
		}
	}
}

func TestAnErrorThatIsNotTheServicesIsNotSwallowed(t *testing.T) {
	bug := errors.New("a bug")
	broken := func(plan) error { return bug }
	outcomes, stopped, err := CarryOut([]plan{changing("a"), changing("b")}, broken, true, "things", MaxChanges)
	if !errors.Is(err, bug) || outcomes != nil || stopped != nil {
		t.Fatalf("outcomes %v, stopped %v, error %v", outcomes, stopped, err)
	}
	refused := func(plan) error { return errs.Inputf("not that") }
	if _, _, err := CarryOut([]plan{changing("a")}, refused, true, "things", MaxChanges); !errs.Is(err, errs.Input) {
		t.Fatalf("error %v", err)
	}
}
