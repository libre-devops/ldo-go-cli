package policy

import (
	"regexp"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// The resource a policy rule is evaluated against, and the value of each field it names.
//
// A resource is its JSON as Resource Manager gives it (az resource show, an export, a
// GET): type and name, and id, location, kind, tags, properties and the rest when it has
// them. A rule names a field one of three ways: one of the fields Azure Policy reads
// itself (name, fullName, kind, type, location written without spaces in lower case, id,
// identity.type, identity.userAssignedIdentities, extendedLocation.name and .type, and the
// tags); an alias, which reads the property its Catalogue entry gives (an alias of another
// resource type reads nothing, as in Azure); or an expression that gives one of those.
//
// An alias with [*] selects every member of an array: a field condition on one is true
// when it is true of every member (and so of no members), and field() gives the members'
// values as an array. Inside a count, the array being counted is bound to the member being
// evaluated: there, the alias reads that member alone.

// The types a rule names a subscription and a resource group by.
const (
	Subscription  = "Microsoft.Resources/subscriptions"
	ResourceGroup = "Microsoft.Resources/subscriptions/resourceGroups"
)

var (
	segmentPattern = regexp.MustCompile(`^[^.\[\]]+(\[\*\])?$`)
	quotedTag      = regexp.MustCompile(`(?i)^tags\[` + pySpace + `*'((?:[^']|'')*)'` + pySpace + `*\]$`)
	bracketTag     = regexp.MustCompile(`(?i)^tags\[(.+)\]$`)
	dottedTag      = regexp.MustCompile(`(?i)^tags\.(.+)$`)
)

// pySpace is a character class of what Python's \s matches.
const pySpace = `[\t\n\v\f\r\x1c-\x1f \x85\p{Z}]`

// Stars is where each star of an alias's path was bound by a count: the path up to it, in
// lower case and joined by dots, and the member chosen there.
type Stars map[string]any

// with is these stars and one more, leaving these as they were.
func (s Stars) with(key string, member any) Stars {
	copied := make(Stars, len(s)+1)
	for name, held := range s {
		copied[name] = held
	}
	copied[key] = member
	return copied
}

// merged is these stars with others', leaving both as they were.
func (s Stars) merged(others Stars) Stars {
	copied := make(Stars, len(s)+len(others))
	for name, held := range s {
		copied[name] = held
	}
	for name, held := range others {
		copied[name] = held
	}
	return copied
}

// Resource is a resource, by its JSON, with its type as a policy rule names it.
type Resource struct {
	Data     object
	Type     string
	ParsedID *microsoft.ResourceID
}

// ResourceFrom is the resource data describes, or an Input error when it is not an object
// with a type. source names it in the message.
func ResourceFrom(data any, source string) (*Resource, error) {
	if source == "" {
		source = "the resource"
	}
	written, ok := value.Normal(data).(object)
	if !ok {
		return nil, errs.Inputf("%s is not a JSON object", source)
	}
	resourceType, _ := get(written, "type").(string)
	if resourceType == "" {
		return nil, errs.Inputf("%s has no type", source).
			WithHint("give the resource as Resource Manager returns it: type, name, and id, location, tags and properties as it has them")
	}
	if lowered := strings.ToLower(resourceType); lowered == "microsoft.resources/resourcegroups" || lowered == strings.ToLower(ResourceGroup) {
		resourceType = ResourceGroup
	}
	made := &Resource{Data: written, Type: resourceType}
	if identifier, isText := get(written, "id").(string); isText {
		if parsed, parses := microsoft.TryParseResourceID(identifier); parses {
			made.ParsedID = &parsed
		}
	}
	return made, nil
}

// ID is the resource's id, or empty.
func (r *Resource) ID() string { return textOr(get(r.Data, "id"), "") }

// Name is the resource's name, or empty.
func (r *Resource) Name() string { return textOr(get(r.Data, "name"), "") }

// FullName is the name with its parents' (server/database), from its id when it has one.
func (r *Resource) FullName() string {
	if r.ParsedID != nil && len(r.ParsedID.Names) > 0 {
		return strings.Join(r.ParsedID.Names, "/")
	}
	return r.Name()
}

// SubscriptionID is the subscription id the resource is in, from its id, or empty.
func (r *Resource) SubscriptionID() string {
	if r.ParsedID == nil {
		return ""
	}
	return r.ParsedID.Subscription
}

// Group is the resource group the resource is in (its own name for a group), or empty.
func (r *Resource) Group() string {
	switch {
	case r.ParsedID == nil:
		return ""
	case r.Type == ResourceGroup:
		return r.ParsedID.Name()
	}
	return r.ParsedID.ResourceGroup
}

// IsType reports whether the resource is of type name, in any case.
func (r *Resource) IsType(name string) bool { return strings.EqualFold(r.Type, name) }

// Found is a field's value: one value (Values[0], nil when missing), or with Collection
// the values of every member a [*] selects.
type Found struct {
	Values     []any
	Collection bool
	Alias      *Alias
	Chains     []Stars
}

// Value is the one value, or nil when there is none.
func (f Found) Value() any {
	if len(f.Values) == 0 {
		return nil
	}
	return f.Values[0]
}

// FunctionValue is the value field() gives: an array for a [*] alias, "" for a value the
// resource does not have (Microsoft's table for missing properties), else the value.
func (f Found) FunctionValue() any {
	if f.Alias != nil && f.Alias.IsArrayMember() {
		return append([]any{}, f.Values...)
	}
	if found := f.Value(); found != nil {
		return found
	}
	return ""
}

// normalLocation is a location as Azure compares it: East US 2 is eastus2.
func normalLocation(found any) any {
	if text, ok := found.(string); ok {
		return strings.ToLower(strings.ReplaceAll(text, " ", ""))
	}
	return found
}

// builtIn is the value of a field Azure Policy reads itself, and false for a name that is
// not one; nil for one the resource does not have.
func builtIn(resource *Resource, name string) (any, bool) {
	data := resource.Data
	switch strings.ToLower(name) {
	case "name":
		return get(data, "name"), true
	case "fullname":
		if full := resource.FullName(); full != "" {
			return full, true
		}
		return nil, true
	case "kind":
		return get(data, "kind"), true
	case "type":
		return resource.Type, true
	case "id":
		return get(data, "id"), true
	case "location":
		return normalLocation(get(data, "location")), true
	case "tags":
		return get(data, "tags"), true
	case "identity.type":
		return nested(data, "identity", "type"), true
	case "identity.userassignedidentities":
		return nested(data, "identity", "userAssignedIdentities"), true
	case "extendedlocation.name":
		return nested(data, "extendedLocation", "name"), true
	case "extendedlocation.type":
		return nested(data, "extendedLocation", "type"), true
	}
	tag, ok := TagName(name)
	if !ok {
		return nil, false
	}
	tags, _ := get(data, "tags").(object)
	found, _ := lookup(tags, tag)
	return found, true
}

// TagName is the tag tags['x'], tags[x] or tags.x names, and false for another field.
func TagName(name string) (string, bool) {
	written := util.PythonStrip(name)
	if found := quotedTag.FindStringSubmatch(written); found != nil {
		return strings.ReplaceAll(found[1], "''", "'"), true
	}
	for _, pattern := range []*regexp.Regexp{bracketTag, dottedTag} {
		if found := pattern.FindStringSubmatch(written); found != nil {
			return found[1], true
		}
	}
	return "", false
}

// nested is the value under keys, each in any case, or nil.
func nested(data object, keys ...string) any {
	var found any = data
	for _, key := range keys {
		mapping, ok := found.(object)
		if !ok {
			return nil
		}
		held, there := lookup(mapping, key)
		if !there {
			return nil
		}
		found = held
	}
	return found
}

// Resolve is the value of the field name in resource, with each [*] in stars bound to the
// member a count chose. It is an Input error for a name that is neither a field nor an
// alias in catalogue.
func Resolve(resource *Resource, name string, catalogue *Catalogue, stars Stars) (Found, error) {
	if found, ok := builtIn(resource, name); ok {
		return Found{Values: []any{found}}, nil
	}
	alias, err := FindAlias(name, catalogue)
	if err != nil {
		return Found{}, err
	}
	return ReadAlias(resource, alias, stars)
}

// FindAlias is the alias name, or an Input error naming the command that fetches it.
func FindAlias(name string, catalogue *Catalogue) (Alias, error) {
	if alias, ok := catalogue.Alias(name); ok {
		return alias, nil
	}
	if _, ok := namespaceOf(name); !ok {
		return Alias{}, errs.Inputf("%s is not a field a policy rule can name", util.PythonRepr(name)).
			WithHint("name a field (name, type, location, tags['x'] ...) or an alias (Microsoft.Storage/storageAccounts/minimumTlsVersion)")
	}
	owner := name[:strings.LastIndex(name, "/")]
	if catalogue.ResourceType(owner) != nil {
		return Alias{}, errs.Inputf("%s is not an alias of %s", name, owner).
			WithHint("Azure refuses a definition with an alias it does not have: check the spelling against the aliases file")
	}
	return Alias{}, errs.Inputf("the alias %s is not in the aliases given", name).WithHint("%s", MissingHint(name, catalogue.Source))
}

// PathSegments is the parts of an alias's path, each a name and [*] when it selects
// members, or an Input error for a path that cannot be followed.
func PathSegments(alias Alias) ([]string, error) {
	segments := strings.Split(alias.Path, ".")
	for _, segment := range segments {
		if !segmentPattern.MatchString(segment) {
			return nil, errs.Inputf("the alias %s reads %s, which cannot be followed offline", alias.Name, alias.Path).
				WithHint("paths of names, each with [*] or not, are followed")
		}
	}
	return segments, nil
}

// ReadAlias is the value, or values, alias reads in resource.
func ReadAlias(resource *Resource, alias Alias, stars Stars) (Found, error) {
	segments, err := PathSegments(alias)
	if err != nil {
		return Found{}, err
	}
	unbound := unboundStar(segments, stars)
	if alias.ResourceType != "" && !resource.IsType(alias.ResourceType) {
		// An alias of another type reads nothing: Azure reads an alias of the resource's own
		// type only.
		values := []any{nil}
		if unbound {
			values = []any{}
		}
		return Found{Values: values, Collection: unbound, Alias: &alias, Chains: []Stars{}}, nil
	}
	walking := &walk{segments: segments, stars: stars}
	walking.visit(resource.Data, 0, "", Stars{})
	return Found{Values: walking.values, Collection: unbound, Alias: &alias, Chains: walking.chains}, nil
}

// starKey is the key in Stars of the path to a segment.
func starKey(prefix, segment string) string {
	if prefix == "" {
		return strings.ToLower(segment)
	}
	return prefix + "." + strings.ToLower(segment)
}

func unboundStar(segments []string, stars Stars) bool {
	prefix := ""
	for _, segment := range segments {
		prefix = starKey(prefix, segment)
		if _, bound := stars[prefix]; strings.HasSuffix(segment, "[*]") && !bound {
			return true
		}
	}
	return false
}

// walk is every value a path reaches, with the member chosen at each star on the way.
type walk struct {
	segments []string
	stars    Stars
	values   []any
	chains   []Stars
}

func (w *walk) visit(node any, index int, prefix string, chain Stars) {
	if index == len(w.segments) {
		w.values = append(w.values, node)
		w.chains = append(w.chains, chain)
		return
	}
	segment := w.segments[index]
	name, star := strings.CutSuffix(segment, "[*]")
	here := starKey(prefix, segment)
	var child any
	there := false
	if mapping, ok := node.(object); ok {
		child, there = lookup(mapping, name)
	}
	if !star {
		w.step(child, there, index, here, chain)
		return
	}
	if member, bound := w.stars[here]; bound {
		w.visit(member, index+1, here, chain.with(here, member))
		return
	}
	if members, ok := child.([]any); ok {
		for _, member := range members {
			w.visit(member, index+1, here, chain.with(here, member))
		}
	}
}

func (w *walk) step(child any, there bool, index int, here string, chain Stars) {
	if there && child != nil {
		w.visit(child, index+1, here, chain)
		return
	}
	// A missing property: null, or no members at all when a star comes after it.
	for _, segment := range w.segments[index+1:] {
		if strings.HasSuffix(segment, "[*]") {
			return
		}
	}
	w.values = append(w.values, nil)
	w.chains = append(w.chains, chain)
}

// StarPrefix is the path, in lower case, of the array a count on alias counts, or an
// Input error when the alias does not end in [*].
func StarPrefix(alias Alias) ([]string, error) {
	segments, err := PathSegments(alias)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(alias.Name, "[*]") || !strings.HasSuffix(segments[len(segments)-1], "[*]") {
		return nil, errs.Inputf("count.field must be an alias of an array's members, ending [*], not %s", alias.Name)
	}
	lowered := make([]string, len(segments))
	for index, segment := range segments {
		lowered[index] = strings.ToLower(segment)
	}
	return lowered, nil
}

// under reports whether the path segments starts with prefix.
func under(prefix, segments []string) bool {
	if len(segments) < len(prefix) {
		return false
	}
	for index, part := range prefix {
		if strings.ToLower(segments[index]) != part {
			return false
		}
	}
	return true
}
