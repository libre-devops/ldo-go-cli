package securityincidents

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Turning what a person gives for a field into what ServiceNow stores, checked against the
// field as the instance defines it.
//
// A choice is given by its value or its label (1, 1 - High or High); a reference by its
// sys_id or by the name it is shown by (a group's name, a person's name, user ID or email);
// a list of either with commas between. Anything that does not fit (a choice the field has
// not got, a name that finds nobody, or finds two) stops the raise before anything is sent.

// choicesNamed is how many choices an error names before it stops.
const choicesNamed = 12

var (
	// numberKinds are the types whose value is a number, and dateKinds a date, or a date and
	// a time.
	numberKinds = map[string]bool{"integer": true, "decimal": true, "float": true, "longint": true, "percent_complete": true}
	dateKinds   = map[string]bool{"glide_date_time": true, "glide_date": true, "due_date": true}
	datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?: \d{2}:\d{2}(?::\d{2})?)?$`)
	numeric     = regexp.MustCompile(`^-?\d+(?:\.\d+)?$`)
	flags       = map[string]string{"true": "true", "yes": "true", "1": "true", "false": "false", "no": "false", "0": "false"}
	// rank is the "1 - " a label such as "1 - High" starts with.
	rank = regexp.MustCompile(`^\d+\s*-\s*`)
)

// Lookup is what resolving a reference needs: the record of a table that some text names,
// as its sys_id and the name it is shown by.
type Lookup interface {
	Reference(ctx context.Context, table, text string) (id, shown string, err error)
}

// Resolve is text for field, as the value ServiceNow stores and as a person reads it.
// dependsOn is the stored value of the field this one's choices depend on (the category,
// for a subcategory), when it is being set too.
func Resolve(ctx context.Context, field Field, text string, lookup Lookup, dependsOn string) (stored, shown string, err error) {
	switch {
	case field.System():
		return "", "", errs.Inputf("%s cannot be set: the instance fills it in", field.Name)
	case field.ReadOnly:
		return "", "", errs.Inputf("%s cannot be set: it is read only", field.Name)
	case field.Kind == "glide_list":
		return listOf(ctx, field, text, lookup)
	case !field.FreeText():
		return Choose(field, text, dependsOn)
	case field.Kind == "reference" && field.Reference != "":
		return lookup.Reference(ctx, field.Reference, text)
	}
	stored, err = plain(field, text)
	return stored, text, err
}

// Choose is the choice of field that text is, as its value and its label: found by its
// value, else its label, else its label without the rank it starts with (High for
// 1 - High), case ignored.
func Choose(field Field, text, dependsOn string) (value, label string, err error) {
	lowered := util.ASCIILower(text)
	for _, match := range []func(Choice) bool{
		func(one Choice) bool { return one.Value == text },
		func(one Choice) bool { return util.ASCIILower(one.Label) == lowered },
		func(one Choice) bool { return util.ASCIILower(rank.ReplaceAllString(one.Label, "")) == lowered },
	} {
		found := matching(field.Choices, dependsOn, match)
		if len(found) == 1 {
			return found[0].Value, found[0].Label, nil
		}
		if len(found) > 1 {
			named := make([]string, len(found))
			for index, one := range found {
				named[index] = one.Label + " (" + one.Value + ")"
			}
			return "", "", errs.Ambiguousf("%s: %s could be any of %s", field.Name, util.PythonRepr(text), strings.Join(named, ", ")).
				WithHint("give the value in brackets")
		}
	}
	return "", "", errs.Inputf("%s has no choice %s", field.Name, util.PythonRepr(text)).WithHint("%s", choicesHint(field, text))
}

// matching are the choices that go with dependsOn (any when it is empty) and match, one for
// each value: the last of those that share one, in the place of the first.
func matching(choices []Choice, dependsOn string, match func(Choice) bool) []Choice {
	var found []Choice
	for _, one := range choices {
		if dependsOn != "" && one.DependsOn != "" && one.DependsOn != dependsOn || !match(one) {
			continue
		}
		if held := slices.IndexFunc(found, func(other Choice) bool { return other.Value == one.Value }); held >= 0 {
			found[held] = one
		} else {
			found = append(found, one)
		}
	}
	return found
}

// choicesHint names the choices field has, and the one text was most likely meant to be.
func choicesHint(field Field, text string) string {
	var labels []string
	for _, one := range field.Choices {
		if !slices.Contains(labels, one.Label) {
			labels = append(labels, one.Label)
		}
	}
	shown := strings.Join(labels[:min(len(labels), choicesNamed)], ", ")
	if len(labels) > choicesNamed {
		shown += ", ..."
	}
	return didYouMean(text, labels) + "it takes " + shown + " (" + brand.Suggest("snow sir choices "+field.Name) + " lists them)"
}

// didYouMean is the start of a hint that names what word was most likely meant to be, or
// nothing.
func didYouMean(word string, names []string) string {
	near, found := util.Closest(word, names)
	if !found {
		return ""
	}
	return "did you mean " + util.PythonRepr(near) + "? "
}

// listOf is a list field's value: each item, with commas between, as a choice or a
// reference.
func listOf(ctx context.Context, field Field, text string, lookup Lookup) (stored, shown string, err error) {
	var values, names []string
	for _, item := range strings.Split(text, ",") {
		item = util.PythonStrip(item)
		if item == "" {
			continue
		}
		value, name := item, item
		switch {
		case len(field.Choices) > 0:
			value, name, err = Choose(field, item, "")
		case field.Reference != "":
			value, name, err = lookup.Reference(ctx, field.Reference, item)
		}
		if err != nil {
			return "", "", err
		}
		values, names = append(values, value), append(names, name)
	}
	if len(values) == 0 {
		return "", "", errs.Inputf("%s: give at least one, with commas between", field.Name)
	}
	return strings.Join(values, ","), strings.Join(names, ", "), nil
}

// plain is a value of no choices and no reference, checked against the field's type.
func plain(field Field, text string) (string, error) {
	trimmed := util.PythonStrip(text)
	number, date := numberKinds[field.Kind], dateKinds[field.Kind]
	if field.Kind == "boolean" {
		if flag, known := flags[strings.ToLower(trimmed)]; known {
			return flag, nil
		}
		return "", errs.Inputf("%s takes true or false, not %s", field.Name, util.PythonRepr(text))
	}
	if number && !numeric.MatchString(trimmed) {
		return "", errs.Inputf("%s takes a number, not %s", field.Name, util.PythonRepr(text))
	}
	if date && !datePattern.MatchString(trimmed) {
		return "", errs.Inputf("%s takes a date, not %s", field.Name, util.PythonRepr(text)).
			WithHint("give it as YYYY-MM-DD or YYYY-MM-DD HH:MM:SS, in UTC")
	}
	if length := utf8.RuneCountInString(text); field.MaxLength > 0 && length > field.MaxLength {
		return "", errs.Inputf("%s takes %d characters at most; this has %d", field.Name, field.MaxLength, length)
	}
	if number || date {
		return trimmed, nil
	}
	return text, nil
}
