package policy

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// What an Azure Policy definition decides about a resource, offline.
//
// Evaluate takes a definition, the parameters' values and a resource, and says what Azure
// would do, in Azure's order:
//
//  1. The effect: then.effect, read from its parameter. Disabled stops there.
//  2. The mode. Azure never evaluates the Microsoft.Resources types other than
//     subscriptions and resource groups. Indexed evaluates only the types that take tags
//     and a location (the aliases file records which), and neither subscriptions nor
//     resource groups.
//  3. Applicability. For AuditIfNotExists and DeployIfNotExists the whole if decides:
//     false, and the rule does not apply. For every other effect only the type, name and
//     kind conditions decide, as Microsoft's applicability rules give: the type conditions
//     always, and name and kind only beside other conditions. A rule with a location
//     condition does not apply to subscriptions.
//  4. Compliance. The if evaluated in full. False is compliant. True is the effect: Append
//     and Modify give the resource as the change leaves it (an Append that would change a
//     value already set is a deny); the IfNotExists effects look for a related resource
//     of details.type that meets the existenceCondition, and finding one is compliant.
//
// A function Azure cannot evaluate (a *Failure) fails the evaluation, which Azure answers
// with a deny: the outcome is failed.

// The outcomes that are not an effect.
const (
	Compliant     = "compliant"
	NotApplicable = "not_applicable"
	Failed        = "failed"
)

// Effects is every effect that can be evaluated, as Azure writes it, by its name in lower
// case; EffectNames lists them in order.
var (
	EffectNames = []string{"Append", "Audit", "AuditAction", "AuditIfNotExists", "Deny", "DenyAction",
		"DeployIfNotExists", "Disabled", "Manual", "Modify"}
	Effects = func() map[string]string {
		found := map[string]string{}
		for _, name := range EffectNames {
			found[strings.ToLower(name)] = name
		}
		return found
	}()
)

var ifNotExists = map[string]bool{"AuditIfNotExists": true, "DeployIfNotExists": true}

// quiet are the outcomes that are not Azure acting on the resource.
var quiet = map[string]bool{Compliant: true, NotApplicable: true, "Disabled": true}

var deciding = []string{"type", "name", "kind"}

// Result is what a definition decides about one resource.
//
// Outcome is compliant, not_applicable, failed or the effect Azure applies (Deny, Audit,
// Modify ...); Reason says why. ResourceAfter is the resource as Append or Modify leaves
// it, and Related the related resource that made an IfNotExists effect compliant.
type Result struct {
	Definition    string
	Resource      string
	ResourceType  string
	Effect        string
	Outcome       string
	Reason        string
	ResourceAfter object
	Related       string
	Trace         []Step
}

// Acts reports whether Azure would act on the resource: deny, audit, change or flag it,
// or fail to evaluate (which denies a request).
func (r *Result) Acts() bool { return !quiet[r.Outcome] }

// JSON is the result as -o json gives it.
func (r *Result) JSON() object {
	data := object{
		{Key: "definition", Value: r.Definition}, {Key: "resource", Value: r.Resource},
		{Key: "resource_type", Value: r.ResourceType}, {Key: "effect", Value: r.Effect},
		{Key: "outcome", Value: r.Outcome}, {Key: "acts", Value: r.Acts()}, {Key: "reason", Value: r.Reason},
	}
	if r.ResourceAfter != nil {
		data = append(data, object{{Key: "resource_after", Value: r.ResourceAfter}}...)
	}
	if r.Related != "" {
		data = append(data, object{{Key: "related", Value: r.Related}}...)
	}
	if len(r.Trace) > 0 {
		data = append(data, object{{Key: "trace", Value: StepsJSON(r.Trace)}}...)
	}
	return data
}

// StepsJSON is trace steps as -o json gives them.
func StepsJSON(steps []Step) []any {
	found := make([]any, len(steps))
	for index, step := range steps {
		found[index] = object{
			{Key: "path", Value: step.ShownPath()}, {Key: "condition", Value: step.Condition},
			{Key: "value", Value: step.Value}, {Key: "result", Value: step.Result}, {Key: "where", Value: step.Where},
		}
	}
	return found
}

// Settings is what an evaluation reads besides the definition and the resource.
type Settings struct {
	Parameters object
	Catalogue  *Catalogue
	Now        time.Time
	Related    []*Resource
	Request    object
	Explain    bool
}

// Evaluate is what definition decides about resource. It is an Input error for a
// definition or resource that cannot be evaluated (an alias not in the catalogue, an
// operator Azure does not have); a function that fails is the failed outcome.
func Evaluate(definition *Definition, resource *Resource, settings Settings) (*Result, error) {
	evaluation := newRun(definition, resource, settings)
	result, err := evaluation.result()
	var failed *Failure
	if errors.As(err, &failed) {
		return evaluation.finish(Failed, failed.Error()+" Azure fails the evaluation, and a failed evaluation denies a request."), nil
	}
	return result, err
}

// run is one evaluation: the definition, the resource and the settings, and what is found.
type run struct {
	definition *Definition
	resource   *Resource
	settings   Settings
	trace      []Step
	effect     string
	context    *Context
}

func newRun(definition *Definition, resource *Resource, settings Settings) *run {
	context := &Context{
		Resource: resource, Catalogue: settings.Catalogue, Parameters: settings.Parameters, Now: settings.Now,
		Request: settings.Request,
		Policy: object{{Key: "assignmentId", Value: ""}, {Key: "definitionId", Value: definition.ID},
			{Key: "setDefinitionId", Value: ""}, {Key: "definitionReferenceId", Value: ""}},
	}
	return &run{definition: definition, resource: resource, settings: settings, trace: []Step{}, context: context}
}

func (r *run) result() (*Result, error) {
	effect, err := r.readEffect()
	if err != nil {
		return nil, err
	}
	r.effect = effect
	if effect == "Disabled" {
		return r.finish("Disabled", "the effect is Disabled, so Azure does not evaluate the rule"), nil
	}
	skipped, err := r.modeSkips()
	if err != nil {
		return nil, err
	}
	if skipped != "" {
		return r.finish(NotApplicable, skipped), nil
	}
	if ifNotExists[effect] {
		return r.ifNotExists()
	}
	refused, err := r.applicability()
	if err != nil {
		return nil, err
	}
	if refused != "" {
		return r.finish(NotApplicable, refused), nil
	}
	matched, err := r.matches()
	if err != nil {
		return nil, err
	}
	if !matched {
		return r.finish(Compliant, "the if is false, so the resource is compliant"), nil
	}
	return r.act()
}

func (r *run) finish(outcome, reason string) *Result {
	resource := r.resource.ID()
	if resource == "" {
		resource = r.resource.Name()
	}
	result := &Result{Definition: r.definition.Name, Resource: resource, ResourceType: r.resource.Type,
		Effect: r.effect, Outcome: outcome, Reason: reason, Trace: []Step{}}
	if r.settings.Explain {
		result.Trace = r.trace
	}
	return result
}

// conditions evaluates conditions against the resource, recording each step unless
// deciding applicability (counted).
func (r *run) conditions(counted map[string]bool) *Conditions {
	var trace *[]Step
	if counted == nil {
		trace = &r.trace
	}
	return NewConditions(r.context, trace, counted, r.definition.Where)
}

func (r *run) rulePart(name string) (any, string, error) {
	key, ok := ruleKey(r.definition.Rule, name)
	if !ok {
		return nil, "", errs.Inputf("%s: the policy rule has no %s", r.definition.Where(), name)
	}
	held, _ := r.definition.Rule.Get(key)
	return held, key, nil
}

func (r *run) then() (object, error) {
	held, key, err := r.rulePart("then")
	if err != nil {
		return nil, err
	}
	then, ok := held.(object)
	if !ok {
		return nil, errs.Inputf("%s: then is an object", r.definition.Where(key))
	}
	return then, nil
}

func (r *run) readEffect() (string, error) {
	then, err := r.then()
	if err != nil {
		return "", err
	}
	key, ok := ruleKey(then, "effect")
	if !ok {
		return "", errs.Inputf("%s: then has no effect", r.definition.Where("then"))
	}
	held, _ := then.Get(key)
	given, err := EvaluateText(held, r.conditions(nil).Scope())
	if err != nil {
		return "", err
	}
	effect, ok := Effects[strings.ToLower(pyStr(given))]
	if !ok {
		return "", errs.Inputf("%s: %s is not an effect that can be evaluated", r.definition.Where("then", key), pyRepr(given)).
			WithHint("the effects: %s", strings.Join(EffectNames, ", "))
	}
	return effect, nil
}

func (r *run) modeSkips() (string, error) {
	resource := r.resource
	groupOrSubscription := resource.IsType(Subscription) || resource.IsType(ResourceGroup)
	if strings.HasPrefix(strings.ToLower(resource.Type), "microsoft.resources/") && !groupOrSubscription {
		return fmt.Sprintf("Azure Policy evaluates no %s: of the Microsoft.Resources types it evaluates only "+
			"subscriptions and resource groups", resource.Type), nil
	}
	if r.definition.Mode != "Indexed" {
		return "", nil
	}
	if groupOrSubscription {
		return "a rule in Indexed mode evaluates no subscriptions or resource groups", nil
	}
	found := r.settings.Catalogue.ResourceType(resource.Type)
	if found == nil {
		namespace, _, _ := strings.Cut(resource.Type, "/")
		return "", errs.Inputf("Indexed mode evaluates only types with tags and a location, and the aliases given do "+
			"not say whether %s has them", resource.Type).WithHint("%s", MissingHint(namespace, r.settings.Catalogue.Source))
	}
	if !found.Indexed() {
		return fmt.Sprintf("a rule in Indexed mode evaluates only types with tags and a location, and %s has not both",
			resource.Type), nil
	}
	return "", nil
}

func (r *run) matches() (bool, error) {
	condition, key, err := r.rulePart("if")
	if err != nil {
		return false, err
	}
	return r.conditions(nil).Test(condition, []any{key}, false)
}

func (r *run) applicability() (string, error) {
	condition, key, err := r.rulePart("if")
	if err != nil {
		return "", err
	}
	names, other := fieldNames(condition)
	if names["location"] && r.resource.IsType(Subscription) {
		return "the rule has a location condition, so does not apply to subscriptions", nil
	}
	counted := countedFields(names, other)
	applies, err := r.conditions(counted).Test(condition, []any{key}, false)
	if err != nil || applies {
		return "", err
	}
	shown := make([]string, 0, len(counted))
	for name := range counted {
		shown = append(shown, name)
	}
	sort.Strings(shown)
	which := strings.Join(shown, ", ")
	if which == "" {
		which = "type"
	}
	return fmt.Sprintf("the rule's %s conditions do not match the resource", which), nil
}

func (r *run) act() (*Result, error) {
	switch r.effect {
	case "Append":
		return r.appendEffect()
	case "Modify":
		return r.modify()
	}
	return r.finish(r.effect, "the if is true, so Azure applies "+r.effect), nil
}

// fieldNames is the field names (lower case) the rule's field conditions name as written,
// and whether it has any other condition: a value or count condition, or a field given by
// an expression.
func fieldNames(condition any) (map[string]bool, bool) {
	names := map[string]bool{}
	other := false
	stack := []any{condition}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if items, ok := node.([]any); ok {
			stack = append(stack, items...)
			continue
		}
		mapping, ok := node.(object)
		if !ok {
			continue
		}
		logical := false
		for _, pair := range mapping {
			switch strings.ToLower(pair.Key) {
			case "allof", "anyof", "not":
				stack = append(stack, pair.Value)
				logical = true
			}
		}
		if logical {
			continue
		}
		given, isText := written(mapping, "field").(string)
		if isText && !IsExpression(given) {
			names[strings.ToLower(given)] = true
		} else {
			other = true
		}
	}
	return names, other
}

// countedFields is the fields whose conditions decide applicability (Microsoft's
// applicability rules): the type always; name and kind only beside other conditions;
// nothing at all when there is no type condition and nothing else.
func countedFields(names map[string]bool, other bool) map[string]bool {
	found := map[string]bool{}
	for _, name := range deciding {
		if names[name] {
			found[name] = true
		}
	}
	for name := range names {
		if !found[name] {
			other = true
		}
	}
	if !other {
		if found["type"] {
			return map[string]bool{"type": true}
		}
		return map[string]bool{}
	}
	return found
}

// EvaluateDeep is found with every expression in it evaluated, however deep.
func EvaluateDeep(found any, scope Scope) (any, error) {
	switch v := found.(type) {
	case object:
		made := object{}
		for _, pair := range v {
			held, err := EvaluateDeep(pair.Value, scope)
			if err != nil {
				return nil, err
			}
			made = made.Set(pair.Key, held)
		}
		return made, nil
	case []any:
		made := make([]any, len(v))
		for index, item := range v {
			held, err := EvaluateDeep(item, scope)
			if err != nil {
				return nil, err
			}
			made[index] = held
		}
		return made, nil
	}
	return EvaluateText(found, scope)
}

// The IfNotExists effects ------------------------------------------------------------------

func (r *run) details() (any, error) {
	then, err := r.then()
	if err != nil {
		return nil, err
	}
	key, ok := ruleKey(then, "details")
	if !ok {
		return nil, errs.Inputf("%s: %s needs details", r.definition.Where("then"), r.effect)
	}
	held, _ := then.Get(key)
	return held, nil
}

func (r *run) ifNotExists() (*Result, error) {
	matched, err := r.matches()
	if err != nil {
		return nil, err
	}
	if !matched {
		return r.finish(NotApplicable, "the if is false, so "+r.effect+" does not apply"), nil
	}
	held, err := r.details()
	if err != nil {
		return nil, err
	}
	details, ok := held.(object)
	if !ok {
		return nil, errs.Inputf("%s: details is an object", r.definition.Where("then", "details"))
	}
	looked, err := readWanted(details, r.conditions(nil).Scope(), r.resource)
	if err != nil {
		return nil, err
	}
	candidates := []*Resource{}
	for _, item := range r.settings.Related {
		if looked.holds(item) {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		return r.finish(r.effect, "no related "+looked.resourceType+" was given where the rule looks"), nil
	}
	conditionKey, hasCondition := ruleKey(details, "existenceCondition")
	for _, candidate := range candidates {
		met := true
		if hasCondition {
			condition, _ := details.Get(conditionKey)
			if met, err = r.exists(candidate, condition, conditionKey); err != nil {
				return nil, err
			}
		}
		if met {
			result := r.finish(Compliant, fmt.Sprintf("the related %s %s meets the existence condition",
				looked.resourceType, candidate.Name()))
			result.Related = candidate.ID()
			if result.Related == "" {
				result.Related = candidate.Name()
			}
			return result, nil
		}
	}
	return r.finish(r.effect, "no related "+looked.resourceType+" meets the existence condition"), nil
}

func (r *run) exists(candidate *Resource, condition any, key string) (bool, error) {
	context := &Context{
		Resource: candidate, Catalogue: r.settings.Catalogue, Parameters: r.settings.Parameters, Now: r.settings.Now,
		Request: r.settings.Request, Policy: r.context.Policy, FunctionResource: r.resource,
	}
	checker := NewConditions(context, &r.trace, nil, r.definition.Where)
	return checker.Test(condition, []any{"then", "details", key}, false)
}

// wanted is the related resource an IfNotExists effect looks for, and where.
type wanted struct {
	resourceType string
	name         string
	group        string
	scope        string
	resource     *Resource
}

func readWanted(details object, scope Scope, resource *Resource) (wanted, error) {
	part := func(name string) (string, error) {
		key, ok := ruleKey(details, name)
		if !ok {
			return "", nil
		}
		held, _ := details.Get(key)
		found, err := EvaluateText(held, scope)
		if err != nil {
			return "", err
		}
		return textOr(found, ""), nil
	}
	looked := wanted{resource: resource}
	var err error
	if looked.resourceType, err = part("type"); err != nil {
		return wanted{}, err
	}
	if looked.resourceType == "" {
		return wanted{}, errs.Inputf("an IfNotExists effect needs details.type, the related resource's type")
	}
	if looked.name, err = part("name"); err != nil {
		return wanted{}, err
	}
	if looked.group, err = part("resourceGroupName"); err != nil {
		return wanted{}, err
	}
	if looked.scope, err = part("existenceScope"); err != nil {
		return wanted{}, err
	}
	if looked.scope == "" {
		looked.scope = "ResourceGroup"
	}
	return looked, nil
}

// holds reports whether candidate is a resource the effect looks for, where it looks.
func (w wanted) holds(candidate *Resource) bool {
	if !candidate.IsType(w.resourceType) {
		return false
	}
	if w.name != "" {
		name := strings.ToLower(w.name)
		if name != strings.ToLower(candidate.Name()) && name != strings.ToLower(candidate.FullName()) {
			return false
		}
	}
	return w.placed(candidate)
}

func (w wanted) placed(candidate *Resource) bool {
	// A related resource or a resource without an id is taken to be where the rule looks,
	// so a test case can leave ids out.
	if candidate.ParsedID == nil || w.resource.ParsedID == nil {
		return true
	}
	child := strings.HasPrefix(strings.ToLower(w.resourceType), strings.ToLower(w.resource.Type)+"/")
	parent := candidate.ParsedID.Parent
	if child || parent != nil {
		own := strings.ToLower(w.resource.ID())
		return strings.HasPrefix(strings.ToLower(candidate.ID()), own+"/") || parent != nil && strings.ToLower(parent.ID) == own
	}
	if !strings.EqualFold(candidate.SubscriptionID(), w.resource.SubscriptionID()) {
		return false
	}
	if strings.EqualFold(w.scope, "subscription") {
		return true
	}
	group := w.group
	if group == "" {
		group = w.resource.Group()
	}
	return strings.EqualFold(candidate.Group(), group)
}
