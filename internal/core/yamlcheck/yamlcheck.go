// Package yamlcheck is YAML checked for what stops it being read, and for what its
// readers read differently. It is the Python ldo's core.yaml_check.
//
// YAML is read here as YAML 1.2 has it (core/yamlreader), as yq reads it. Other readers
// differ, and the one that matters most for infrastructure as code, Terraform's
// yamldecode (go-cty-yaml), agrees with neither 1.2 nor 1.1:
//
//   - it reads y, yes, on, n, no and off as booleans, as YAML 1.1 does, keys included, so
//     the keys on and yes are both "true" and one replaces the other
//   - it rewrites a date as RFC 3339 text: 2026-09-24 is "2026-09-24T00:00:00Z", and a
//     time loses its fraction of a second
//   - it refuses .nan, and reads .inf but cannot then write it to a plan or state
//   - it reads numbers as YAML 1.2 does: 010 is 10, and 12:30 and 1_000 are text
//
// YAML 1.1 (PyYAML, so Ansible and yamllint) types more: 010 is 8, 12:30 is 750, 1_000 is
// 1000 (as yq has it too), and 0o17 and 1e3 are text.
//
// Rules, each a warning: boolean-word, date (values and keys), number-form and non-finite
// (values), and the reader's own duplicate-key. What the reader refuses is an error, by
// the reader's rule (not-yaml, tag ...), and an input with no document is empty. The
// reader stops at its first error, so a text has one at most.
//
// Given a schema (core/jsonschema), each document read is checked against it too, and
// each problem placed at the key or value at fault: the rules are schema-required,
// schema-enum and the like. A text that cannot be read is not checked against it.
//
//	for _, note := range yamlcheck.Check(text, nil) {
//		fmt.Println(note.Line, note.Column, note.Severity, note.Rule, note.Message)
//	}
//
//	schema, err := jsonschema.FromText(schemaText, "rule.schema.json")
//	notes := yamlcheck.Check(text, schema)
//
// The cases it must meet, with the Python ldo and LibreDevOpsHelpers' Test-LdoYaml, are
// fakes/sharedcases' yaml-check.json.
package yamlcheck

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// booleanWords is the words Terraform and YAML 1.1 read as booleans (PyYAML leaves y and
// n as text).
var booleanWords = map[string]bool{
	"y": true, "Y": true, "yes": true, "Yes": true, "YES": true, "on": true, "On": true, "ON": true,
	"n": false, "N": false, "no": false, "No": false, "NO": false, "off": false, "Off": false, "OFF": false,
}

// Each pattern here is matched against the whole of a text, as the Python's fullmatch
// does: it is anchored at both ends.

// yaml11Timestamp is a date or time, as YAML 1.1 (PyYAML) types one.
var yaml11Timestamp = whole(
	`[0-9]{4}-[0-9]{2}-[0-9]{2}` +
		`|[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]*)?` +
		`(?:[ \t]*(?:Z|[-+][0-9]{1,2}(?::[0-9]{2})?))?`)

// Terraform's dates: go-cty-yaml tries Go's time.Parse with these layouts, in order: a
// date and time with a zone (T or t between), a date and time with a space and no zone,
// and a date. A month, day, hour, minute or second is one digit or two; a run of spaces is
// one space; a fraction of a second follows a point or a comma; a zone is Z or +hh:mm.
const (
	terraformDate = `(?P<year>[0-9]{4})-(?P<month>[0-9]{1,2})-(?P<day>[0-9]{1,2})`
	terraformTime = `(?P<hour>[0-9]{1,2}):(?P<minute>[0-9]{1,2}):(?P<second>[0-9]{1,2})(?:[.,][0-9]+)?`
)

var terraformLayouts = []*regexp.Regexp{
	whole(terraformDate + "[Tt]" + terraformTime + `(?P<zone>Z|[-+][0-9]{2}:[0-9]{2})`),
	whole(terraformDate + " +" + terraformTime),
	whole(terraformDate),
}

// Numbers as YAML 1.1 (PyYAML) types them; infinity and NaN are non-finite's.
var (
	yaml11Int = whole(
		`[-+]?0b[0-1_]+|[-+]?0[0-7_]+|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x[0-9a-fA-F_]+` +
			`|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+`)
	yaml11Float = whole(
		`[-+]?[0-9][0-9_]*\.[0-9_]*(?:[eE][-+][0-9]+)?|\.[0-9][0-9_]*(?:[eE][-+][0-9]+)?` +
			`|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*`)
	// yqAsYAML11 is the numbers yq reads as YAML 1.1 does, where 1.2 has text: in binary,
	// and in hexadecimal with a sign (and any with underscores, but in base 60).
	yqAsYAML11 = whole(`[-+]?0b[01_]+|[-+]0x[0-9a-fA-F_]+`)
	nonFinite  = whole(`[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN)`)
)

// whole is pattern as an expression that matches only the whole of a text.
func whole(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`\A(?:` + pattern + `)\z`)
}

// Check is what is wrong with text as YAML, in order: what stops it being read (an error,
// the first only), warnings where readers read it differently, and with a schema what
// each document breaks of it. schema may be nil.
func Check(text string, schema *jsonschema.Schema) []jsontext.Note {
	found := yamlreader.Scan(text)
	notes := append([]jsontext.Note{}, found.Notes...)
	for _, plain := range found.Plains {
		if note, noted := plainNote(plain); noted {
			notes = append(notes, note)
		}
	}
	if found.Err != nil {
		notes = append(notes, errorNote(found.Err))
	}
	if schema != nil && found.Places != nil {
		notes = append(notes, schemaNotes(schema, found.Documents, found.Places)...)
	}
	sort.SliceStable(notes, func(first, second int) bool {
		if notes[first].Line != notes[second].Line {
			return notes[first].Line < notes[second].Line
		}
		return notes[first].Column < notes[second].Column
	})
	return notes
}

// TerraformBoolean is what Terraform's yamldecode makes of text written plain when it
// takes it for a boolean, as YAML 1.1 does and core/yamlreader does not (yes, on, off
// ...); taken is false when it does not.
func TerraformBoolean(text string) (truth, taken bool) {
	truth, taken = booleanWords[text]
	return truth, taken
}

// TerraformDate is what Terraform's yamldecode makes of text written plain when it takes
// it for a date: RFC 3339 text, with no fraction of a second; taken is false when it does
// not.
func TerraformDate(text string) (rewritten string, taken bool) {
	for _, layout := range terraformLayouts {
		found := layout.FindStringSubmatch(text)
		if found == nil {
			continue
		}
		parts := map[string]string{}
		for index, name := range layout.SubexpNames() {
			if name != "" {
				parts[name] = found[index]
			}
		}
		return rfc3339(parts)
	}
	return "", false
}

// YAML11Number is what YAML 1.1 (PyYAML) makes of text written plain when it takes it for
// a number, but for infinity and NaN: a whole number (a json.Number) or a float64, as
// core/value has them. taken is false when it does not, and for a whole number of more
// than 4300 digits, which Python cannot write.
func YAML11Number(text string) (number any, taken bool) {
	bare := strings.ReplaceAll(text, "_", "")
	if yaml11Int.MatchString(text) {
		return yaml11Whole(bare)
	}
	if yaml11Float.MatchString(text) {
		return yaml11Real(bare), true
	}
	return nil, false
}

// Notes -----------------------------------------------------------------------------------

func schemaNotes(schema *jsonschema.Schema, documents []any, places *yamlreader.Places) []jsontext.Note {
	notes := []jsontext.Note{}
	for number, document := range documents {
		for _, problem := range schema.Check(document) {
			line, column := places.At(number, problem.Path, problem.Key)
			notes = append(notes, jsontext.Note{
				Line: line, Column: column, Severity: problem.Severity, Rule: problem.Rule,
				Message: problem.Message,
			})
		}
	}
	return notes
}

func errorNote(err error) jsontext.Note {
	var notYAML *yamlreader.NotYAMLError
	if errors.As(err, &notYAML) {
		hint := ""
		if notYAML.Hint() != "" {
			hint = " (" + notYAML.Hint() + ")"
		}
		return jsontext.Note{
			Line: notYAML.Line, Column: notYAML.Column, Severity: "error", Rule: notYAML.Rule,
			Message: notYAML.Detail + hint,
		}
	}
	return jsontext.Note{Line: 1, Column: 1, Severity: "error", Rule: "empty", Message: err.Error()}
}

func plainNote(plain yamlreader.Plain) (jsontext.Note, bool) {
	message, noted := booleanWord(plain)
	if !noted {
		message, noted = date(plain)
	}
	rule := "date"
	if _, word := booleanWords[plain.Text]; word {
		rule = "boolean-word"
	}
	if !noted && !plain.Key {
		message, noted = nonFiniteNumber(plain.Text)
		rule = "non-finite"
		if !noted {
			message, noted = numberForm(plain.Text)
			rule = "number-form"
		}
	}
	if !noted {
		return jsontext.Note{}, false
	}
	return jsontext.Note{
		Line: plain.Line, Column: plain.Column, Severity: "warning", Rule: rule, Message: message,
	}, true
}

func booleanWord(plain yamlreader.Plain) (string, bool) {
	truth, taken := booleanWords[plain.Text]
	if !taken {
		return "", false
	}
	word := strconv.FormatBool(truth)
	if plain.Key {
		return "the key " + plain.Text + ` is text, as YAML 1.2 and yq read it, but "` + word + `" to ` +
			"Terraform's yamldecode and YAML 1.1, so the same key as any other meaning " + word + " " +
			"in its map: quote it", true
	}
	return plain.Text + " is text, as YAML 1.2 and yq read it, but " + word + " to Terraform's " +
		"yamldecode and YAML 1.1: quote it to keep it text, or write " + word, true
}

func date(plain yamlreader.Plain) (string, bool) {
	rewritten, taken := TerraformDate(plain.Text)
	if rewritten == plain.Text { // written as Terraform writes it, so it reads the same
		taken = false
	}
	yaml11 := yaml11Timestamp.MatchString(plain.Text)
	if !taken && !yaml11 {
		return "", false
	}
	others := []string{}
	if taken {
		others = append(others, `Terraform's yamldecode makes it "`+rewritten+`"`)
	}
	if yaml11 {
		kind := "a date"
		if strings.Contains(plain.Text, ":") {
			kind = "a date and time"
		}
		if len(others) > 0 {
			others = append(others, "YAML 1.1 "+kind)
		} else {
			others = append(others, kind+" to YAML 1.1")
		}
	}
	readers := "YAML 1.2, yq and Terraform"
	if taken {
		readers = "YAML 1.2 and yq"
	}
	written := plain.Text
	if plain.Key {
		written = "the key " + plain.Text
	}
	return written + " is text, as " + readers + " read it, but " + strings.Join(others, ", and ") + ": " +
		"quote it to keep it as written", true
}

func nonFiniteNumber(text string) (string, bool) {
	if !nonFinite.MatchString(text) {
		return "", false
	}
	what := "infinity, which Terraform's yamldecode reads but cannot write to a plan or state"
	if strings.Contains(strings.ToLower(text), "nan") {
		what = "NaN (not a number), which Terraform's yamldecode refuses"
	}
	return text + " is " + what + ", and JSON cannot hold: quote it to keep it text", true
}

func numberForm(text string) (string, bool) {
	theirs, taken := YAML11Number(text)
	ours, err := yamlreader.CoreValue(text)
	if err != nil { // too long to write: the reader refuses one, so none comes here
		return "", false
	}
	if !taken && !value.IsNumber(ours) {
		return "", false
	}
	if taken && sameNumber(theirs, ours) {
		return "", false
	}
	yq := ""
	if taken && yqAsYAML11Number(text) {
		yq = " and yq"
	}
	readers := "to YAML 1.1 (PyYAML, Ansible)" + yq
	theirText := "text"
	if taken {
		theirText = shown(theirs)
	}
	if _, isText := ours.(string); isText {
		return text + " is text, as YAML 1.2 and Terraform read it, but " + theirText + " " +
			readers + ": quote it to keep it text, or write " + theirText + " for the number", true
	}
	return text + " is " + shown(ours) + ", as YAML 1.2 and Terraform read it, but " + theirText + " " +
		readers + ": write " + shown(ours) + ", or quote it to keep it text", true
}

// sameNumber reports whether two numbers are of one type (both whole, or both floats)
// and the same.
func sameNumber(first, second any) bool {
	if a, whole := value.Big(first); whole {
		b, both := value.Big(second)
		return both && a.Cmp(b) == 0
	}
	a, isFloat := first.(float64)
	b, both := second.(float64)
	return isFloat && both && a == b
}

func yqAsYAML11Number(text string) bool {
	return (strings.Contains(text, "_") && !strings.Contains(text, ":")) || yqAsYAML11.MatchString(text)
}

// shown is a number as YAML every reader takes for that number.
func shown(number any) string {
	return strings.TrimRight(yamltext.Dumps(number, 2, nil), "\n")
}

// Readers ---------------------------------------------------------------------------------

// rfc3339 is a date and time as Go's time.RFC3339 writes it, or false when Go's
// time.Parse refuses it: a month, day, hour, minute or second out of range.
func rfc3339(parts map[string]string) (string, bool) {
	year, month, day := digits(parts["year"]), digits(parts["month"]), digits(parts["day"])
	hour, minute, second := digits(parts["hour"]), digits(parts["minute"]), digits(parts["second"])
	if month < 1 || month > 12 || day < 1 || day > daysIn(month, year) {
		return "", false
	}
	if hour > 23 || minute > 59 || second > 59 {
		return "", false
	}
	written, has := parts["zone"]
	zone, taken := zoneOf(written, has)
	if !taken {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d%s", year, month, day, hour, minute, second, zone), true
}

// digits is a short run of digits as a number, and 0 for none.
func digits(text string) int {
	number, _ := strconv.Atoi(text)
	return number
}

func daysIn(month, year int) int {
	if month == 2 {
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	}
	switch month {
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// zoneOf is a zone as Go writes it in RFC 3339: Z for none and for an offset of nothing,
// else the offset in hours and minutes (+00:60 is +01:00). It is false for an offset Go
// refuses (more than 24 hours, or 60 minutes).
func zoneOf(written string, has bool) (string, bool) {
	if !has || written == "Z" {
		return "Z", true
	}
	hours, minutes := digits(written[1:3]), digits(written[4:6])
	if hours > 24 || minutes > 60 {
		return "", false
	}
	total := hours*60 + minutes
	if total == 0 {
		return "Z", true
	}
	return fmt.Sprintf("%s%02d:%02d", written[:1], total/60, total%60), true
}
