// Package util holds small helpers shared across the packages: names, the name meant,
// OData literals, timestamps and durations.
package util

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

var (
	guidPattern = regexp.MustCompile(`^(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// What a host name can hold (letters, digits, dots, hyphens and underscores), and no
	// more, so a name checked by RequireHost is safe inside a query's string literal.
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$`)
	separators  = regexp.MustCompile(`[,\s]+`)
	// What every shell reads as it stands.
	shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	// Some Microsoft APIs return seven fractional digits; the layouts below read nine.
	durationPart = regexp.MustCompile(`(?i)(\d+)\s*([dhms])`)
)

// IsGUID reports whether value is a GUID in the 8-4-4-4-12 form.
func IsGUID(value string) bool {
	return guidPattern.MatchString(strings.TrimSpace(value))
}

// RequireGUID is value as a lowercase GUID, else an Input error saying "not <what>".
//
// An id that goes into a URL path or a filter comes through here first, so a path is
// never built from anything else. what names it, with its article: "an object id".
func RequireGUID(value, what string) (string, error) {
	if !IsGUID(value) {
		return "", errs.Inputf("not %s: %q", what, value)
	}
	return strings.ToLower(strings.TrimSpace(value)), nil
}

// ShortName is the host part of a name: web01.corp.example.com is web01.
func ShortName(name string) string {
	name = strings.TrimRight(strings.TrimSpace(name), ".")
	short, _, _ := strings.Cut(name, ".")
	return short
}

// RequireHost is value as a device name that can go into a query, else an Input error.
//
// Only the characters a host name holds are let in, so no quote, space or operator can
// reach the query around it. A trailing dot (an absolute FQDN) is dropped.
func RequireHost(value string) (string, error) {
	name := strings.TrimRight(strings.TrimSpace(value), ".")
	if !hostPattern.MatchString(name) {
		return "", errs.Inputf("%q is not a device name that can go in a query", value).
			WithHint("use the host name or FQDN, e.g. web01 or web01.corp.example")
	}
	return name, nil
}

// CandidateNames are the names to try for one device, most specific first: the FQDN,
// then the short host name. Entra and Defender do not record Linux host names
// consistently, so a lookup that misses on the FQDN retries on the short name.
func CandidateNames(name string) []string {
	full := strings.TrimRight(strings.TrimSpace(name), ".")
	short := ShortName(full)
	if strings.EqualFold(short, full) {
		return []string{full}
	}
	return []string{full, short}
}

// SplitNames splits comma- or whitespace-separated names, dropping blanks and repeats:
// ["a,b", "c  d", "A"] is [a b c d]. A command can take "X,Y,Z" as one argument, as
// several, or as lines from a file. Repeats are matched ignoring case, the first
// spelling kept.
func SplitNames(values []string) []string {
	seen := map[string]bool{}
	var names []string
	for _, value := range values {
		for _, name := range separators.Split(value, -1) {
			folded := strings.ToLower(name)
			if name != "" && !seen[folded] {
				seen[folded] = true
				names = append(names, name)
			}
		}
	}
	return names
}

// reprSingle and reprDouble escape a string's inside as Python's repr does, between single
// quotes and between double quotes: backslashes, that quote, and the control characters
// its own escapes name. reprControls then writes any other control character as \xNN.
var (
	reprSingle = strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	reprDouble = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
)

// PythonSpace reports whether a character is white space to Python's str.isspace, strip and
// split: the usual ones, the information separators U+001C to U+001F (which unicode.IsSpace
// leaves out), and Unicode's spaces.
func PythonSpace(char rune) bool {
	switch {
	case char >= 0x09 && char <= 0x0d, char >= 0x1c && char <= 0x20, char == 0x85, char == 0xa0,
		char == 0x1680, char >= 0x2000 && char <= 0x200a, char == 0x2028, char == 0x2029,
		char == 0x202f, char == 0x205f, char == 0x3000:
		return true
	}
	return false
}

// PythonStrip is text without the white space at its ends, as Python's str.strip leaves
// it. What a person types is trimmed with it, so that a name of nothing but an information
// separator is nothing here too, as it is to the Python ldo.
func PythonStrip(text string) string {
	return strings.TrimFunc(text, PythonSpace)
}

// PythonRepr is value quoted as Python's repr quotes a string: in single quotes, or in double
// quotes when it holds a single quote and no double one, with backslashes, the quote and
// the characters that do not print escaped. A message that shows a value from a service this way reads
// as the Python ldo's does, and the value cannot end its quotes early.
func PythonRepr(value string) string {
	if strings.Contains(value, "'") && !strings.Contains(value, `"`) {
		return `"` + reprControls(reprDouble.Replace(value)) + `"`
	}
	return "'" + reprControls(reprSingle.Replace(value)) + "'"
}

// reprControls is escaped text with each character Python does not call printable left in
// it written as an escape, as Python writes them, so that it can be seen: a control
// character (all but a tab, a line feed and a carriage return, which the replacers named),
// and outside ASCII a space other than the plain one, a format character, a private-use
// one and one not assigned (\xa0, \u200b, \U000e0001).
func reprControls(escaped string) string {
	var out strings.Builder
	for _, char := range escaped {
		switch {
		case char >= 0x20 && char < 0x7f, char >= 0x80 && unicode.IsPrint(char):
			out.WriteRune(char)
		case char <= 0xff:
			fmt.Fprintf(&out, `\x%02x`, char)
		case char <= 0xffff:
			fmt.Fprintf(&out, `\u%04x`, char)
		default:
			fmt.Fprintf(&out, `\U%08x`, char)
		}
	}
	return out.String()
}

// ShellQuote is word for a shell to read back, quoted as Python's shlex.quote quotes it.
func ShellQuote(word string) string {
	if shellSafe.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'"'"'`) + "'"
}

// ODataString quotes value as an OData string literal, doubling embedded single quotes.
func ODataString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// ODataDatetime is a UTC OData datetime literal, 2026-09-24T10:11:12Z, never quoted.
func ODataDatetime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05Z")
}

var datetimeLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05.999999999-0700",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02",
}

// ParseDatetime reads an ISO 8601 timestamp from an API as a UTC time.
//
// It is the zero time for empty or unreadable values rather than an error, because one
// odd record should not fail a whole listing, and for Microsoft's "not known" dates
// (0001-01-01, and 1601-01-01 from Windows).
func ParseDatetime(value any) time.Time {
	text, ok := value.(string)
	if !ok {
		return time.Time{}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return time.Time{}
	}
	for _, layout := range datetimeLayouts {
		parsed, err := time.Parse(layout, text)
		if err != nil {
			continue
		}
		if parsed.Year() < 1900 {
			return time.Time{}
		}
		return parsed.UTC()
	}
	return time.Time{}
}

var unitSeconds = map[string]int{"d": 86400, "h": 3600, "m": 60, "s": 1}

// ParseDuration reads 90, 90s, 15m, 2h, 1h30m or 7d as a duration. A bare number is
// seconds. Anything else, zero included, is an Input error.
func ParseDuration(text string) (time.Duration, error) {
	value := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(text), " ", ""))
	seconds := 0
	if number, err := strconv.Atoi(value); err == nil && value != "" {
		seconds = number
	} else {
		parts := durationPart.FindAllStringSubmatch(value, -1)
		joined := ""
		for _, part := range parts {
			joined += part[1] + part[2]
			number, _ := strconv.Atoi(part[1])
			seconds += number * unitSeconds[part[2]]
		}
		if len(parts) == 0 || joined != value {
			return 0, errs.Inputf("cannot read the duration %q", text).
				WithHint("use e.g. 90, 90s, 15m, 2h, 1h30m or 7d")
		}
	}
	if seconds <= 0 {
		return 0, errs.Inputf("the duration %q must be more than zero", text)
	}
	return time.Duration(seconds) * time.Second, nil
}

// FormatSpan is a span as a person would give it: 7d, 12h or 30m when it is a whole
// number of them, else as FormatDuration writes it.
func FormatSpan(span time.Duration) string {
	seconds := int(span.Seconds())
	for _, unit := range []struct {
		name string
		size int
	}{{"d", 86400}, {"h", 3600}, {"m", 60}} {
		if seconds != 0 && seconds%unit.size == 0 {
			return fmt.Sprintf("%d%s", seconds/unit.size, unit.name)
		}
	}
	return FormatDuration(span)
}

// FormatDuration renders a duration compactly: 45s, 12m 05s, 3h 07m, 2d 04h.
func FormatDuration(span time.Duration) string {
	seconds := int(span.Seconds())
	if seconds < 0 {
		seconds = -seconds
	}
	days, seconds := seconds/86400, seconds%86400
	hours, seconds := seconds/3600, seconds%3600
	minutes, seconds := seconds/60, seconds%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %02dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %02dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm %02ds", minutes, seconds)
	}
	return fmt.Sprintf("%ds", seconds)
}

// Grouped is value to places decimal places with its thousands grouped by commas, as
// Python's "{:,.2f}" writes it: 1234.5 is 1,234.50.
func Grouped(value float64, places int) string {
	text := strconv.FormatFloat(value, 'f', places, 64)
	sign := ""
	if strings.HasPrefix(text, "-") {
		sign, text = "-", text[1:]
	}
	whole, fraction, hasFraction := strings.Cut(text, ".")
	var grouped []string
	for len(whole) > 3 {
		grouped = append([]string{whole[len(whole)-3:]}, grouped...)
		whole = whole[:len(whole)-3]
	}
	grouped = append([]string{whole}, grouped...)
	text = sign + strings.Join(grouped, ",")
	if hasFraction {
		text += "." + fraction
	}
	return text
}

// Closest is the name word was most likely meant to be: the same but for case, else
// within a few letters (a third of its length, at least one), the first of the nearest;
// "" and false when none is that close.
func Closest(word string, names []string) (string, bool) {
	lowered := ASCIILower(word)
	best, found := "", false
	nearest := max(1, len([]rune(word))/3) + 1
	for _, name := range names {
		distance := EditDistance(lowered, ASCIILower(name))
		if distance < nearest {
			best, found, nearest = name, true, distance
		}
	}
	return best, found
}

// ASCIILower is text with A to Z in lower case and nothing else changed, as JSON Schema
// and the PowerShell twin compare names (strings.ToLower changes more than ASCII).
func ASCIILower(text string) string {
	lowered := []byte(text)
	for index, char := range lowered {
		if char >= 'A' && char <= 'Z' {
			lowered[index] = char + 32
		}
	}
	return string(lowered)
}

// EditDistance is how many letters to add, drop or change to make one text the other
// (Levenshtein), counted in characters, as Python counts them.
func EditDistance(first, second string) int {
	other := []rune(second)
	previous := make([]int, len(other)+1)
	for column := range previous {
		previous[column] = column
	}
	row := 0
	for _, char := range first {
		row++
		current := make([]int, 1, len(other)+1)
		current[0] = row
		for column, otherChar := range other {
			cost := 1
			if char == otherChar {
				cost = 0
			}
			current = append(current, min(previous[column+1]+1, current[column]+1, previous[column]+cost))
		}
		previous = current
	}
	return previous[len(other)]
}
