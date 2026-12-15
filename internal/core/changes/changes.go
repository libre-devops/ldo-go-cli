// Package changes is what everything that changes a tenant or a site shares: one change
// as a person is shown it, the words for what became of it, and carrying plans out within
// a limit.
//
// A feature plans its own changes (microsoft/incidents, atlassian/jira, microsoft/pim). Its
// plan is whatever it needs to make them, and embeds Plan: the changes a person is shown,
// and a problem saying why the thing cannot be changed at all. CarryOut then makes each
// plan's changes, or only says what it would do: nothing unless told to write, nothing at
// all when more would change than the limit, and nothing more after a change fails.
package changes

import "github.com/libre-devops/ldo-go-cli/internal/core/errs"

// MaxChanges is the most one run changes unless told: a slip in a list is caught before it
// is a hundred things changed.
const MaxChanges = 20

// What happened to something, or would.
const (
	ToChange     = "to change"
	Changed      = "changed"
	AsAsked      = "as asked already"
	Failed       = "failed"
	NotAttempted = "not attempted"
)

// Change is one thing that would change: what (status, tags, comment and so on), and its
// value before and after. A list is a []string; nothing is nil.
type Change struct {
	Field  string
	Before any
	After  any
}

// Plan is what every feature's plan holds, whatever else it needs to make its changes.
type Plan struct {
	// Changes is what would change. Empty when everything is as asked already.
	Changes []Change
	// Problem is why the thing cannot be changed at all, or nothing.
	Problem string
}

// Planned is the plan itself: a feature's plan embeds Plan, and so is a Holder.
func (p Plan) Planned() Plan { return p }

// Holder is what CarryOut needs of a feature's plan: the Plan it holds.
type Holder interface{ Planned() Plan }

// Outcome is a plan, and what became of it: to change, changed, as asked already, failed,
// not attempted, or the plan's problem.
type Outcome[P Holder] struct {
	Plan   P
	Result string
}

// CarryOut gives what became of each of plans, in order, and the service's error that
// stopped the changes if one did. change makes one plan's changes; what names the things
// changed (incidents), for the error. Nothing is changed unless write, and nothing at all
// when more would change than limit: that is the error returned last, as is any error
// from change that is not the service's. After a failure the rest are not attempted.
func CarryOut[P Holder](plans []P, change func(P) error, write bool, what string, limit int) ([]Outcome[P], *errs.Error, error) {
	toChange := 0
	for _, one := range plans {
		if len(one.Planned().Changes) > 0 {
			toChange++
		}
	}
	if write && toChange > limit {
		return nil, nil, errs.Inputf("%d %s would change, and the most in one run is %d", toChange, what, limit).
			WithHint("run it without writing to see them, then raise the limit")
	}
	outcomes := make([]Outcome[P], 0, len(plans))
	var stopped *errs.Error
	for _, one := range plans {
		planned := one.Planned()
		switch {
		case len(planned.Changes) == 0:
			outcomes = append(outcomes, Outcome[P]{one, orElse(planned.Problem, AsAsked)})
		case !write:
			outcomes = append(outcomes, Outcome[P]{one, ToChange})
		case stopped != nil:
			outcomes = append(outcomes, Outcome[P]{one, NotAttempted})
		default:
			err := change(one)
			if err != nil && !errs.Is(err, errs.API) {
				return nil, nil, err
			}
			result := Changed
			if err != nil {
				stopped, result = errs.As(err), Failed
			}
			outcomes = append(outcomes, Outcome[P]{one, result})
		}
	}
	return outcomes, stopped, nil
}

func orElse(text, fallback string) string {
	if text != "" {
		return text
	}
	return fallback
}
