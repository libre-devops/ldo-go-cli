package detections

// A case's expected result rows (its output): each one must match a row of the query's
// result of its own on the columns it gives, in any order. Other columns are not compared.
//
// A value is written as a row's value is (Typed), by the type of the result's column: a
// time as -6h, now or a time with its zone, a number as a number. Two equal expected rows
// need two result rows. Each expected row that matches none is said, with the result rows
// nearest it.

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// nearestRows is how many of the result's rows a miss names, the nearest first.
const nearestRows = 2

// expectedValue is one value of an expected row, as read: which of the result's columns it
// is for, that column's Kusto type, and the value as it compares.
type expectedValue struct {
	at    int
	kind  string
	value any
}

// OutputProblems is what is wrong with result given the rows a case expects in it: a value
// that cannot be read as its column's type, a column the result does not have, and each
// expected row no result row of its own matches. Times are counted back from now.
func OutputProblems(output []yamltext.Ordered, result Result, now time.Time) []string {
	problems := []string{}
	expected := make([][]expectedValue, len(output))
	for number, row := range output {
		read, wrong := readExpected(number, row, result, now)
		problems = append(problems, wrong...)
		expected[number] = read
	}
	if len(problems) > 0 {
		return problems
	}
	matches := make([][]bool, len(expected))
	for number, row := range expected {
		matches[number] = make([]bool, len(result.Rows))
		for index, actual := range result.Rows {
			matches[number][index] = matched(row, actual) == len(row)
		}
	}
	for _, number := range unmatched(matches) {
		problems = append(problems, missed(number, output[number], expected[number], result))
	}
	return problems
}

// readExpected is an expected row's values as its columns' types hold them, and what
// cannot be read.
func readExpected(number int, row yamltext.Ordered, result Result, now time.Time) (read []expectedValue, wrong []string) {
	for _, pair := range row {
		at := slices.Index(result.Columns, pair.Key)
		if at < 0 {
			wrong = append(wrong, fmt.Sprintf("the result has no column %s, which output[%d] gives", pair.Key, number))
			continue
		}
		kind := kindOf(result, at, pair.Value)
		typed, err := Typed(kind, pair.Value)
		if err != nil {
			wrong = append(wrong, fmt.Sprintf("output[%d].%s is a %s column: %v", number, pair.Key, kind, err))
			continue
		}
		if when, isTime := typed.(When); isTime {
			typed = when.moment(now)
		}
		read = append(read, expectedValue{at, kind, comparable(kind, typed)})
	}
	return read, wrong
}

// kindOf is the Kusto type of the result's column at: as the engine gave it, or else as the
// column's values say, with what a case writes for it.
func kindOf(result Result, at int, written any) string {
	if len(result.Types) > 0 {
		return result.Types[at]
	}
	var sample any
	for _, row := range result.Rows {
		if held := cell(row, at); held != nil && held != "" {
			sample = held
			break
		}
	}
	switch held := sample.(type) {
	case bool:
		return "bool"
	case yamltext.Ordered, []any:
		return "dynamic"
	case string:
		if _, isText := written.(string); isText && !util.ParseDatetime(held).IsZero() {
			return "datetime"
		}
		return "string"
	}
	if value.IsNumber(sample) {
		return "real"
	}
	return "string"
}

// cell is a row's value at a column, and nil past its end.
func cell(row []any, at int) any {
	if at < len(row) {
		return row[at]
	}
	return nil
}

// comparable is a value, as a case or the engine gives it, in the form the two compare in.
// Kusto gives an empty text for a null string, so empty and null are one.
func comparable(kind string, held any) any {
	if held == nil || held == "" {
		return nil
	}
	if _, isTime := held.(time.Time); isTime {
		return held
	}
	switch kind {
	case "datetime":
		// A case gives no more than a millionth of a second, and Kusto a tenth of one.
		if moment := util.ParseDatetime(held); !moment.IsZero() {
			return moment.Truncate(time.Microsecond)
		}
		return nil
	case "int", "long", "real", "decimal":
		return floatOf(held)
	case "guid":
		return pythonLower(textOf(held))
	case "timespan":
		return spanOf(textOf(held))
	case "dynamic":
		if text, isText := held.(string); isText {
			if parsed, err := jsontext.Loads(text); err == nil {
				return parsed
			}
		}
	}
	return held
}

// textOf is a value as Python's str writes it.
func textOf(held any) string {
	if text, isText := held.(string); isText {
		return text
	}
	return pytext.Repr(held)
}

// floatOf is a number, or text that writes one (as the engine gives a decimal), as a
// float, and nil for anything else.
func floatOf(held any) any {
	switch v := held.(type) {
	case bool:
		if v {
			return 1.0
		}
		return 0.0
	case string:
		text := trimSpace(v)
		if parsed, err := strconv.ParseFloat(text, 64); err == nil && !strings.ContainsAny(text, "xX") {
			return parsed
		}
		return nil
	}
	if number, isNumber := value.Float(held); isNumber {
		return number
	}
	return nil
}

var spanForm = regexp.MustCompile(`^(-?)(?:([0-9]+)\.)?([0-9]+):([0-9]+):([0-9]+(?:\.[0-9]+)?)$`)

// spanParts is a timespan as a number of seconds and millionths of one, both below zero for
// a span that is.
type spanParts struct {
	seconds int64
	micros  int64
}

// spanOf is the timespan text writes, however many digits its hours have, or the text
// itself when it writes none.
func spanOf(text string) any {
	parts := spanForm.FindStringSubmatch(text)
	if parts == nil {
		return text
	}
	total := int64(0)
	for index, size := range []int64{86400, 3600, 60} {
		if parts[index+2] == "" {
			continue
		}
		count, err := strconv.ParseInt(parts[index+2], 10, 64)
		if err != nil || count > mostDays*86400/size {
			return text
		}
		total += count * size
	}
	seconds, err := strconv.ParseFloat(parts[5], 64)
	if err != nil || seconds > mostDays*86400 {
		return text
	}
	whole, fraction := math.Modf(seconds)
	micros := int64(math.RoundToEven(fraction * 1e6))
	span := spanParts{total + int64(whole) + micros/1e6, micros % 1e6}
	if parts[1] != "" {
		span = spanParts{-span.seconds, -span.micros}
	}
	return span
}

// equal is Python's ==, which a case's values are compared with: numbers by value, true
// as 1 and false as 0 (the engine answers a bool either way), lists item by item, and maps
// key by key.
func equal(first, second any) bool {
	switch a := first.(type) {
	case nil:
		return second == nil
	case string, spanParts:
		return first == second
	case time.Time:
		b, isTime := second.(time.Time)
		return isTime && a.Equal(b)
	case []any:
		b, isList := second.([]any)
		return isList && slices.EqualFunc(a, b, equal)
	case yamltext.Ordered:
		b, isObject := second.(yamltext.Ordered)
		if !isObject || len(a) != len(b) {
			return false
		}
		for _, pair := range a {
			if other, has := b.Get(pair.Key); !has || !equal(pair.Value, other) {
				return false
			}
		}
		return true
	}
	return value.Same(asNumber(first), asNumber(second))
}

// asNumber is true and false as the numbers Python counts them as, and anything else as it
// is.
func asNumber(held any) any {
	switch held {
	case true:
		return json.Number("1")
	case false:
		return json.Number("0")
	}
	return held
}

// matched is how many of an expected row's values a result row has.
func matched(expected []expectedValue, actual []any) int {
	same := 0
	for _, wanted := range expected {
		if equal(comparable(wanted.kind, cell(actual, wanted.at)), wanted.value) {
			same++
		}
	}
	return same
}

// unmatched is the expected rows left without a result row of their own when as many as can
// be are matched, each result row to one expected row at most.
func unmatched(matches [][]bool) []int {
	owner := map[int]int{}
	var claim func(row int, seen map[int]bool) bool
	claim = func(row int, seen map[int]bool) bool {
		for candidate, fits := range matches[row] {
			if !fits || seen[candidate] {
				continue
			}
			seen[candidate] = true
			if holder, owned := owner[candidate]; !owned || claim(holder, seen) {
				owner[candidate] = row
				return true
			}
		}
		return false
	}
	left := []int{}
	for row := range matches {
		if !claim(row, map[int]bool{}) {
			left = append(left, row)
		}
	}
	return left
}

// missed is an expected row no result row matched, with the result rows nearest it.
func missed(number int, written yamltext.Ordered, expected []expectedValue, result Result) string {
	said := fmt.Sprintf("no result row matches output[%d] %s", number, shownRow(written))
	if len(result.Rows) == 0 {
		return said + ": the result has no rows"
	}
	order := make([]int, len(result.Rows))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(first, second int) int {
		return matched(expected, result.Rows[second]) - matched(expected, result.Rows[first])
	})
	nearest := []string{}
	for _, index := range order[:min(nearestRows, len(order))] {
		values := yamltext.Ordered{}
		for _, pair := range written {
			held := cell(result.Rows[index], slices.Index(result.Columns, pair.Key))
			values = append(values, yamltext.Pair{Key: pair.Key, Value: held})
		}
		nearest = append(nearest, shownRow(values))
	}
	return said + "; nearest: " + strings.Join(nearest, ", ")
}

func shownRow(row yamltext.Ordered) string {
	shown := make([]string, len(row))
	for index, pair := range row {
		text, isText := pair.Value.(string)
		if !isText {
			text = jsontext.Dumps(pair.Value, 0)
		}
		shown[index] = pair.Key + ": " + text
	}
	return "{" + strings.Join(shown, ", ") + "}"
}
