package policy

import (
	"encoding/base64"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// The template functions of encodings, addresses and times.

func base64Function(values []any) (any, error) {
	text, err := textArgument("base64", values[0])
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.EncodeToString([]byte(text)), nil
}

func base64ToString(values []any) (any, error) {
	text, err := textArgument("base64ToString", values[0])
	if err != nil {
		return nil, err
	}
	// Go's decoder passes over line breaks, which Python's, validating, refuses.
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil || strings.ContainsAny(text, "\r\n") || !utf8.Valid(decoded) {
		return nil, failure("base64ToString() cannot decode %s", util.PythonRepr(text))
	}
	return string(decoded), nil
}

func base64ToJSON(values []any) (any, error) {
	text, err := base64ToString(values)
	if err != nil {
		return nil, err
	}
	return jsonFunction([]any{text})
}

// uriComponent is text with every character but the unreserved ones (letters, digits and
// _.-~) written as %XX escapes of its UTF-8 bytes, as Python's quote(text, safe="").
func uriComponent(values []any) (any, error) {
	text, err := textArgument("uriComponent", values[0])
	if err != nil {
		return nil, err
	}
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	for _, char := range []byte(text) {
		if isASCIILetter(rune(char)) || isDigit(rune(char)) || strings.IndexByte("_.-~", char) >= 0 {
			out.WriteByte(char)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hex[char>>4])
		out.WriteByte(hex[char&15])
	}
	return out.String(), nil
}

// uriComponentToString is text with each %XX escape read as a byte, as Python's unquote:
// an escape that is not one is kept as written, and bytes that are not UTF-8 are each
// longest broken sequence a replacement character.
func uriComponentToString(values []any) (any, error) {
	text, err := textArgument("uriComponentToString", values[0])
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	var pending []byte
	for index := 0; index < len(text); index++ {
		if text[index] == '%' && index+2 < len(text) && isHex(text[index+1]) && isHex(text[index+2]) {
			number, _ := strconv.ParseUint(text[index+1:index+3], 16, 8)
			pending = append(pending, byte(number))
			index += 2
			continue
		}
		out.WriteString(replaced(pending))
		pending = pending[:0]
		out.WriteByte(text[index])
	}
	out.WriteString(replaced(pending))
	return out.String(), nil
}

func isHex(char byte) bool {
	return isDigit(rune(char)) || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F'
}

// replaced is bytes read as UTF-8, each longest broken sequence one replacement character,
// as Python's decode(errors="replace") reads them.
func replaced(data []byte) string {
	var out strings.Builder
	for index := 0; index < len(data); {
		char, width := utf8.DecodeRune(data[index:])
		if char != utf8.RuneError || width > 1 {
			out.WriteRune(char)
			index += width
			continue
		}
		out.WriteRune(utf8.RuneError)
		index += brokenLength(data[index:])
	}
	return out.String()
}

// brokenLength is how long the broken UTF-8 sequence data starts with is: its first byte
// and the continuation bytes that could follow it.
func brokenLength(data []byte) int {
	lead := data[0]
	var needed int
	low, high := byte(0x80), byte(0xbf)
	switch {
	case lead >= 0xc2 && lead <= 0xdf:
		needed = 1
	case lead == 0xe0:
		needed, low = 2, 0xa0
	case lead == 0xed:
		needed, high = 2, 0x9f
	case lead >= 0xe1 && lead <= 0xef:
		needed = 2
	case lead == 0xf0:
		needed, low = 3, 0x90
	case lead == 0xf4:
		needed, high = 3, 0x8f
	case lead >= 0xf1 && lead <= 0xf3:
		needed = 3
	default:
		return 1
	}
	count := 1
	for count <= needed && count < len(data) {
		next := data[count]
		if count == 1 && (next < low || next > high) || count > 1 && (next < 0x80 || next > 0xbf) {
			break
		}
		count++
	}
	return count
}

// uri is relative resolved against base.
func uri(values []any) (any, error) {
	base, err := textArgument("uri", values[0])
	if err != nil {
		return nil, err
	}
	relative, err := textArgument("uri", values[1])
	if err != nil {
		return nil, err
	}
	parsedBase, baseErr := url.Parse(base)
	parsedRelative, relativeErr := url.Parse(relative)
	if baseErr != nil || relativeErr != nil {
		return nil, failure("uri() cannot join %s to %s", util.PythonRepr(relative), util.PythonRepr(base))
	}
	return parsedBase.ResolveReference(parsedRelative).String(), nil
}

// span is the first and last address of a single address, a CIDR range or a start-end
// range, and whether they are IPv4.
type span struct {
	first, last netip.Addr
}

func (s span) v4() bool { return s.first.Is4() }

func addressSpan(found any) (span, error) {
	text, err := textArgument("ipRangeContains", found)
	if err != nil {
		return span{}, err
	}
	written := util.PythonStrip(text)
	if written == "" {
		return span{}, failure("ipRangeContains() was given an empty range")
	}
	unreadable := failure("ipRangeContains() cannot read %s as an address range", util.PythonRepr(written))
	var read span
	if start, stop, ranged := strings.Cut(written, "-"); ranged {
		first, firstErr := netip.ParseAddr(util.PythonStrip(start))
		last, lastErr := netip.ParseAddr(util.PythonStrip(stop))
		if firstErr != nil || lastErr != nil {
			return span{}, unreadable
		}
		read = span{first, last}
	} else {
		network, ok := parseNetwork(written)
		if !ok {
			return span{}, unreadable
		}
		read = network
	}
	if read.first.Is4() != read.last.Is4() || read.first.Compare(read.last) > 0 {
		return span{}, unreadable
	}
	return read, nil
}

// parseNetwork is a CIDR range or one address as the span of its addresses.
func parseNetwork(written string) (span, bool) {
	if !strings.Contains(written, "/") {
		address, err := netip.ParseAddr(written)
		return span{address, address}, err == nil
	}
	prefix, err := netip.ParsePrefix(written)
	if err != nil {
		return span{}, false
	}
	first := prefix.Masked().Addr()
	bytes := first.AsSlice()
	for bit := prefix.Bits(); bit < len(bytes)*8; bit++ {
		bytes[bit/8] |= 1 << (7 - bit%8)
	}
	last, _ := netip.AddrFromSlice(bytes)
	return span{first, last}, true
}

func ipRangeContains(values []any) (any, error) {
	outer, err := addressSpan(values[0])
	if err != nil {
		return nil, err
	}
	inner, err := addressSpan(values[1])
	if err != nil {
		return nil, err
	}
	if outer.v4() != inner.v4() {
		return nil, failure("ipRangeContains() cannot compare IPv4 with IPv6")
	}
	return outer.first.Compare(inner.first) <= 0 && inner.last.Compare(outer.last) <= 0, nil
}

// Times -----------------------------------------------------------------------------------

var (
	isoDate     = regexp.MustCompile(`^(?:([0-9]{4})-([0-9]{2})-([0-9]{2})|([0-9]{4})([0-9]{2})([0-9]{2}))`)
	isoClock    = regexp.MustCompile(`^([0-9]{2})(?::?([0-9]{2})(?::?([0-9]{2})(?:[.,]([0-9]{1,6}))?)?)?`)
	isoZone     = regexp.MustCompile(`^(?:Z|([+-])([0-9]{2})(?::?([0-9]{2}))?)$`)
	longerFrac  = regexp.MustCompile(`(\.[0-9]{6})[0-9]+`)
	firstLetter = regexp.MustCompile(`[A-Za-z]`)
)

// ParseTime is an ISO 8601 date and time, up to seven decimals of a second, in UTC: UTC
// when it gives no zone. It is a Failure for anything else.
func ParseTime(found any) (time.Time, error) {
	text, ok := found.(string)
	if !ok {
		return time.Time{}, failure("%s is not a date and time", kind(found))
	}
	moment, ok := isoTime(longerFrac.ReplaceAllString(util.PythonStrip(text), "$1"))
	if !ok {
		return time.Time{}, failure("%s is not an ISO 8601 date and time", util.PythonRepr(text))
	}
	return moment, nil
}

// isoTime reads a date, and then a separator and a time of day with an optional zone, as
// Python's datetime.fromisoformat reads them.
func isoTime(text string) (time.Time, bool) {
	date := isoDate.FindStringSubmatch(text)
	if date == nil {
		return time.Time{}, false
	}
	if date[1] == "" {
		date = []string{date[0], date[4], date[5], date[6]}
	}
	year, month, day := atoi(date[1]), atoi(date[2]), atoi(date[3])
	if year < 1 || month < 1 || month > 12 || day < 1 || day > time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
		return time.Time{}, false
	}
	rest := text[len(date[0]):]
	clock := [4]int{}
	offset := 0
	if rest != "" {
		_, width := utf8.DecodeRuneInString(rest)
		var ok bool
		clock, offset, ok = timeOfDay(rest[width:])
		if !ok {
			return time.Time{}, false
		}
	}
	local := time.Date(year, time.Month(month), day, clock[0], clock[1], clock[2], clock[3]*1000, time.UTC)
	return local.Add(-time.Duration(offset) * time.Second), true
}

// timeOfDay is the hours, minutes, seconds and microseconds text gives, and its zone's
// offset in seconds.
func timeOfDay(text string) ([4]int, int, bool) {
	found := isoClock.FindStringSubmatch(text)
	if found == nil {
		return [4]int{}, 0, false
	}
	fraction := found[4]
	if fraction != "" {
		fraction += strings.Repeat("0", 6-len(fraction))
	}
	clock := [4]int{atoi(found[1]), atoi(found[2]), atoi(found[3]), atoi(fraction)}
	if clock[0] > 23 || clock[1] > 59 || clock[2] > 59 {
		return [4]int{}, 0, false
	}
	zone := text[len(found[0]):]
	if zone == "" {
		return clock, 0, true
	}
	parts := isoZone.FindStringSubmatch(zone)
	if parts == nil {
		return [4]int{}, 0, false
	}
	offset := atoi(parts[2])*3600 + atoi(parts[3])*60
	if parts[1] == "-" {
		offset = -offset
	}
	if offset <= -86400 || offset >= 86400 {
		return [4]int{}, 0, false
	}
	return clock, offset, true
}

func atoi(digits string) int {
	number, _ := strconv.Atoi(digits)
	return number
}

func addDays(values []any) (any, error) {
	moment, err := ParseTime(values[0])
	if err != nil {
		return nil, err
	}
	days, err := wholeArgument("addDays", values[1])
	if err != nil {
		return nil, err
	}
	// Python's dates run from the year 1 to 9999, about 3.65 million days.
	count := clamped(days)
	if count > 4_000_000 || count < -4_000_000 {
		return nil, failure("addDays() reaches past the years a date can have")
	}
	later := moment.AddDate(0, 0, count)
	if later.Year() < 1 || later.Year() > 9999 {
		return nil, failure("addDays() reaches past the years a date can have")
	}
	return PolicyTime(later), nil
}

func utcNow(scope Scope, values []any) (any, error) {
	if len(values) == 0 {
		return PolicyTime(scope.Now()), nil
	}
	layout, err := textArgument("utcNow", values[0])
	if err != nil {
		return nil, err
	}
	return dotnetTime(scope.Now().UTC(), layout)
}

// layoutParts are the parts of a .NET date layout that are read offline.
var layoutParts = map[string]string{"yyyy": "2006", "MM": "01", "dd": "02", "HH": "15", "mm": "04", "ss": "05"}

// dotnetTime is moment written in a .NET layout: u, d, o, or one of yyyy, MM, dd, HH, mm
// and ss with anything but letters between them. A run of one letter is one part of the
// layout (dddd, a day's name, is not dd twice).
func dotnetTime(moment time.Time, layout string) (string, error) {
	switch layout {
	case "u":
		return moment.Format("2006-01-02 15:04:05Z"), nil
	case "d":
		return moment.Format("01/02/2006"), nil
	case "o":
		return PolicyTime(moment), nil
	}
	var out strings.Builder
	for _, run := range layoutRuns(layout) {
		first, _ := utf8.DecodeRuneInString(run)
		if !isLetter(first) {
			out.WriteString(run)
			continue
		}
		part, ok := layoutParts[run]
		if !ok {
			return "", errs.Inputf("utcNow(%s) cannot be evaluated offline", util.PythonRepr(layout)).
				WithHint("utcNow() is read offline with no layout, 'u', 'd', 'o', or one made of yyyy, MM, dd, HH, mm and ss")
		}
		out.WriteString(moment.Format(part))
	}
	return out.String(), nil
}

// layoutRuns is a layout split into runs of one ASCII letter, and runs of anything else.
func layoutRuns(layout string) []string {
	runs := []string{}
	for layout != "" {
		at := firstLetter.FindStringIndex(layout)
		switch {
		case at == nil:
			runs = append(runs, layout)
			layout = ""
		case at[0] > 0:
			runs = append(runs, layout[:at[0]])
			layout = layout[at[0]:]
		default:
			stop := 1
			for stop < len(layout) && layout[stop] == layout[0] {
				stop++
			}
			runs = append(runs, layout[:stop])
			layout = layout[stop:]
		}
	}
	return runs
}
