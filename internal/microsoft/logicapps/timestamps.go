package logicapps

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Timestamps as the Workflow Definition Language reads, shifts and writes them.
//
// Expressions pass times around as ISO 8601 text, and formatDateTime and the other date
// functions write them with .NET format strings: custom ones such as yyyy-MM-ddTHH:mm:ss,
// or the standard o (round trip, the default), s, u and r. Everything is UTC, as utcNow()
// is. A format this does not model is refused, not guessed at. The evaluator says which
// function an error came from.

// standardFormats are the standard .NET formats modelled, as the custom ones they stand
// for.
var standardFormats = map[string]string{
	"o": "yyyy-MM-ddTHH:mm:ss.fffffffK",
	"s": "yyyy-MM-ddTHH:mm:ss",
	"u": "yyyy-MM-dd HH:mm:ssZ",
	"r": "ddd, dd MMM yyyy HH:mm:ss 'GMT'",
}

// spans are the units of time that are always the same length.
var spans = map[string]time.Duration{
	"second": time.Second,
	"minute": time.Minute,
	"hour":   time.Hour,
	"day":    24 * time.Hour,
	"week":   7 * 24 * time.Hour,
}

var (
	monthNames = []string{"", "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	dayNames   = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
)

// ParseTimestamp is value, ISO 8601 text, as a UTC time; a time with no offset is taken as
// UTC. The error says what is wrong with it: "not an ISO 8601 timestamp: 'yesterday'".
func ParseTimestamp(value any) (time.Time, error) {
	moment, err := parseTimestamp(adopt(value))
	return moment, said(err)
}

// FormatTimestamp is moment written with a .NET format string.
func FormatTimestamp(moment time.Time, layout string) (string, error) {
	written, err := formatTimestamp(moment, layout)
	return written, said(err)
}

// ShiftTimestamp is moment moved by amount units: Second, Minute, Hour, Day, Week, Month
// or Year, in any case, with or without an s. The amount is a whole number.
func ShiftTimestamp(moment time.Time, amount any, unit string) (time.Time, error) {
	moved, err := shift(moment, adopt(amount), unit)
	return moved, said(err)
}

// StartOf is the start of moment's hour, day or month.
func StartOf(moment time.Time, unit string) time.Time {
	year, month, day := moment.Date()
	hour := moment.Hour()
	if unit == "day" || unit == "month" {
		hour = 0
	}
	if unit == "month" {
		day = 1
	}
	return time.Date(year, month, day, hour, 0, 0, 0, moment.Location())
}

// said is an error these functions give as a caller sees it: what the Python raises as a
// ValueError is an error saying just that, and nil stays nil.
func said(err error) error {
	var fault *Unhandled
	if errors.As(err, &fault) && fault.Exception == "ValueError" {
		return errors.New(fault.Message)
	}
	return err
}

// Reading ---------------------------------------------------------------------------------

func parseTimestamp(found any) (time.Time, error) {
	text, ok := found.(string)
	if !ok {
		return time.Time{}, raise("ValueError", "a timestamp is text, not %s", repr(found))
	}
	read, ok := fromISO(util.PythonStrip(text))
	if !ok {
		return time.Time{}, raise("ValueError", "not an ISO 8601 timestamp: %s", repr(found))
	}
	moment := read.moment.Add(-read.offset)
	if moment.Year() < 1 || moment.Year() > 9999 {
		return time.Time{}, raise("OverflowError", "date value out of range")
	}
	return moment, nil
}

// isoTime is a time read from ISO 8601 text: its date and time as written, and how far
// ahead of UTC it says it is (zero when it says nothing, or UTC).
type isoTime struct {
	moment time.Time
	offset time.Duration
}

// isoReader reads ISO 8601 text as Python's datetime.fromisoformat does, byte by byte,
// with the same leniencies. Past its end the text reads as a zero byte, as the C string
// Python reads does.
type isoReader struct{ text string }

func (r isoReader) at(index int) byte {
	if index >= 0 && index < len(r.text) {
		return r.text[index]
	}
	return 0
}

// digits reads count digits from index: their value, and where they end.
func (r isoReader) digits(index, count int) (int, int, bool) {
	number := 0
	for range count {
		char := r.at(index)
		if char < '0' || char > '9' {
			return 0, 0, false
		}
		number = number*10 + int(char-'0')
		index++
	}
	return number, index, true
}

// fromISO is datetime.fromisoformat(text), and whether the text is a date and time.
func fromISO(text string) (isoTime, bool) {
	if runeCount(text) < 7 {
		return isoTime{}, false
	}
	reader := isoReader{text}
	separator := reader.separator()
	if separator < 0 {
		return isoTime{}, false
	}
	year, month, day, ok := reader.date(separator)
	if !ok {
		return isoTime{}, false
	}
	var clock isoClock
	var offset time.Duration
	if len(text) > separator {
		start := separator + separatorLength(reader.at(separator))
		var zoned bool
		if clock, offset, zoned, ok = reader.time(start); !ok {
			return isoTime{}, false
		}
		if zoned && (offset <= -24*time.Hour || offset >= 24*time.Hour) {
			return isoTime{}, false
		}
	}
	if !validDate(year, month, day) || clock.hour > 23 || clock.minute > 59 || clock.second > 59 {
		return isoTime{}, false
	}
	moment := time.Date(year, time.Month(month), day, clock.hour, clock.minute, clock.second, clock.microsecond*1000, time.UTC)
	return isoTime{moment: moment, offset: offset}, true
}

// separatorLength is how many bytes the character between the date and the time takes,
// from its first byte.
func separatorLength(first byte) int {
	switch {
	case first&0x80 == 0:
		return 1
	case first&0xf0 == 0xe0:
		return 3
	case first&0xf0 == 0xf0:
		return 4
	}
	return 2
}

// separator is where the date ends: the date formats are told apart by their fifth and
// sixth characters. It is -1 for text no date starts.
func (r isoReader) separator() int {
	length := len(r.text)
	if length == 7 {
		return 7
	}
	if r.at(4) == '-' {
		if r.at(5) != 'W' {
			return 10 // YYYY-MM-DD
		}
		if length > 8 && r.at(8) == '-' { // YYYY-Www-D, or YYYY-Www then a time
			if length == 9 {
				return -1
			}
			if length > 10 && isDigit(rune(r.at(10))) {
				return 8
			}
			return 10
		}
		return 8 // YYYY-Www
	}
	if r.at(4) != 'W' {
		return 8 // YYYYMMDD
	}
	index := 7 // YYYYWww or YYYYWwwd: a time's digits come in pairs
	for index < length && isDigit(rune(r.at(index))) {
		index++
	}
	if index < 9 {
		return index
	}
	if index%2 == 0 {
		return 7
	}
	return 8
}

// date reads the date, which runs to length: YYYY-MM-DD, YYYYMMDD, or a year, a week and
// maybe a day of the week.
func (r isoReader) date(length int) (year, month, day int, ok bool) {
	year, index, ok := r.digits(0, 4)
	if !ok {
		return 0, 0, 0, false
	}
	separated := r.at(index) == '-'
	if separated {
		index++
	}
	if r.at(index) == 'W' {
		return r.weekDate(year, index+1, length, separated)
	}
	if month, index, ok = r.digits(index, 2); !ok {
		return 0, 0, 0, false
	}
	if separated {
		if r.at(index) != '-' {
			return 0, 0, 0, false
		}
		index++
	}
	if day, _, ok = r.digits(index, 2); !ok {
		return 0, 0, 0, false
	}
	return year, month, day, true
}

// weekDate reads a week and a day of the week from index, and gives the date they are.
func (r isoReader) weekDate(year, index, length int, separated bool) (int, int, int, bool) {
	week, index, ok := r.digits(index, 2)
	if !ok {
		return 0, 0, 0, false
	}
	weekday := 1
	if index < length {
		if separated {
			if r.at(index) != '-' {
				return 0, 0, 0, false
			}
			index++
		}
		if weekday, _, ok = r.digits(index, 1); !ok {
			return 0, 0, 0, false
		}
	}
	if year < 1 || year > 9999 || weekday < 1 || weekday > 7 {
		return 0, 0, 0, false
	}
	firstDay := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	firstWeekday := pythonWeekday(firstDay)
	if week < 1 || week > 53 || (week == 53 && firstWeekday != 3 && (firstWeekday != 2 || !isLeap(big.NewInt(int64(year))))) {
		return 0, 0, 0, false
	}
	monday := firstDay.AddDate(0, 0, -firstWeekday)
	if firstWeekday > 3 {
		monday = monday.AddDate(0, 0, 7)
	}
	found := monday.AddDate(0, 0, (week-1)*7+weekday-1)
	return found.Year(), int(found.Month()), found.Day(), true
}

// pythonWeekday is the day of the week as Python counts it: Monday 0 to Sunday 6.
func pythonWeekday(moment time.Time) int { return (int(moment.Weekday()) + 6) % 7 }

// isoClock is a time of day, or an offset from UTC written as one.
type isoClock struct{ hour, minute, second, microsecond int }

// time reads the time from start to the end of the text, and the offset after it when
// there is one (zoned).
func (r isoReader) time(start int) (clock isoClock, offset time.Duration, zoned, ok bool) {
	end := len(r.text)
	zone := start
	for {
		if char := r.at(zone); char == 'Z' || char == '+' || char == '-' {
			break
		}
		zone++
		if zone >= end {
			break
		}
	}
	clock, more, ok := r.clock(start, zone)
	if !ok {
		return clock, 0, false, false
	}
	if zone == end {
		return clock, 0, false, !more
	}
	if r.at(zone) == 'Z' {
		return clock, 0, true, r.at(zone+1) == 0
	}
	sign := time.Duration(1)
	if r.at(zone) == '-' {
		sign = -1
	}
	ahead, more, ok := r.clock(zone+1, end)
	if !ok || more {
		return clock, 0, false, false
	}
	seconds := time.Duration(ahead.hour*3600 + ahead.minute*60 + ahead.second)
	offset = sign * (seconds*time.Second + time.Duration(ahead.microsecond)*time.Microsecond)
	return clock, offset, true, true
}

// clock reads HH, then MM, SS and a fraction as far as they are written, from start to
// end. more says something was left unread where it stopped.
func (r isoReader) clock(start, end int) (clock isoClock, more, ok bool) {
	parts := []*int{&clock.hour, &clock.minute, &clock.second}
	index := start
	separated := true
	for position, part := range parts {
		number, next, ok := r.digits(index, 2)
		if !ok {
			return clock, false, false
		}
		*part, index = number, next
		char := r.at(index)
		index++
		if position == 0 {
			separated = char == ':'
		}
		if index >= end {
			// A decimal mark with no digit after it is not a time: 09:05:07.+01:00.
			return clock, char != 0, char != '.' && char != ','
		}
		if separated && char == ':' {
			continue
		}
		if char == '.' || char == ',' {
			break
		}
		if separated {
			return clock, false, false
		}
		index--
	}
	// The fraction: six digits are kept, to the microsecond, and any more are passed over.
	count := min(end-index, 6)
	fraction, index, ok := r.digits(index, count)
	if !ok {
		return clock, false, false
	}
	for range 6 - count {
		fraction *= 10
	}
	clock.microsecond = fraction
	for isDigit(rune(r.at(index))) {
		index++
	}
	return clock, r.at(index) != 0, true
}

// validDate reports whether the date is one Python's calendar has: years 1 to 9999.
func validDate(year, month, day int) bool {
	if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 {
		return false
	}
	return day <= daysIn(big.NewInt(int64(year)), month)
}

// isLeap reports whether a year is a leap year, however far from now it is.
func isLeap(year *big.Int) bool {
	divides := func(by int64) bool {
		return new(big.Int).Mod(year, big.NewInt(by)).Sign() == 0
	}
	return divides(4) && (!divides(100) || divides(400))
}

// daysIn is how many days a month of a year has.
func daysIn(year *big.Int, month int) int {
	days := []int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month]
	if month == 2 && isLeap(year) {
		days++
	}
	return days
}

// Writing ---------------------------------------------------------------------------------

// formatTimestamp writes moment with a .NET format string. layout is any value an
// expression can give: one that is not text is the fault Python finds in it.
func formatTimestamp(moment time.Time, layout any) (string, error) {
	size, err := length(layout)
	if err != nil {
		return "", err
	}
	format, isText := layout.(string)
	if size == 1 {
		if !isText {
			return "", raise("AttributeError", "'%s' object has no attribute 'lower'", typeName(layout))
		}
		standard, ok := standardFormats[lower(format)]
		if !ok {
			return "", raise("ValueError", "date format not modelled: %s", repr(layout))
		}
		format = standard
	}
	if !isText {
		return "", raise("TypeError", "expected string or bytes-like object, got '%s'", typeName(layout))
	}
	var out strings.Builder
	characters := []rune(format)
	for index := 0; index < len(characters); {
		end := partEnd(characters, index)
		out.WriteString(writePart(characters[index:end], moment))
		index = end
	}
	return out.String(), nil
}

// partEnd is where the part of a format starting at index ends: text in quotes, an
// escaped character, a run of one format letter, or any one character.
func partEnd(format []rune, index int) int {
	char := format[index]
	switch {
	case char == '\'' || char == '"':
		for end := index + 1; end < len(format); end++ {
			if format[end] == char {
				return end + 1
			}
		}
	case char == '\\':
		if index+1 < len(format) {
			return index + 2
		}
	case strings.ContainsRune("yMdHhmsfFtzK", char):
		end := index + 1
		for end < len(format) && format[end] == char {
			end++
		}
		return end
	}
	return index + 1
}

// writePart is one part of a format, written for moment.
func writePart(part []rune, moment time.Time) string {
	count := len(part)
	switch part[0] {
	case '\'', '"':
		if count < 2 {
			return ""
		}
		return string(part[1 : count-1])
	case '\\':
		return string(part[1:])
	case 'y':
		if count == 2 {
			return fmt.Sprintf("%02d", moment.Year()%100)
		}
		return padded(moment.Year(), count)
	case 'M':
		switch {
		case count >= 4:
			return monthNames[moment.Month()]
		case count == 3:
			return monthNames[moment.Month()][:3]
		}
		return padded(int(moment.Month()), count)
	case 'd':
		switch {
		case count >= 4:
			return dayNames[pythonWeekday(moment)]
		case count == 3:
			return dayNames[pythonWeekday(moment)][:3]
		}
		return padded(moment.Day(), count)
	case 'H':
		return padded(moment.Hour(), min(count, 2))
	case 'h':
		hour := moment.Hour() % 12
		if hour == 0 {
			hour = 12
		}
		return padded(hour, min(count, 2))
	case 'm':
		return padded(moment.Minute(), min(count, 2))
	case 's':
		return padded(moment.Second(), min(count, 2))
	case 'f', 'F':
		digits := fmt.Sprintf("%06d0", moment.Nanosecond()/1000) // .NET writes up to seven digits
		digits = digits[:min(count, len(digits))]
		if part[0] == 'F' {
			return strings.TrimRight(digits, "0")
		}
		return digits
	case 't':
		half := "AM"
		if moment.Hour() >= 12 {
			half = "PM"
		}
		return half[:min(count, 2)]
	case 'z':
		switch count {
		case 1:
			return "+0"
		case 2:
			return "+00"
		}
		return "+00:00"
	case 'K':
		return "Z"
	}
	return string(part)
}

// padded is number written with at least width digits.
func padded(number, width int) string { return fmt.Sprintf("%0*d", width, number) }

// Shifting --------------------------------------------------------------------------------

// The furthest Python's times and spans of time reach.
const (
	mostDays    = 999999999
	mostCInt    = 1<<31 - 1
	microsInDay = 24 * 60 * 60 * 1000000
)

// shift is moment moved by amount units. amount and unit are any values an expression can
// give.
func shift(moment time.Time, amount, unit any) (time.Time, error) {
	count, ok := amount.(*big.Int)
	if !ok {
		return time.Time{}, raise("ValueError", "a time interval is a whole number, not %s", repr(amount))
	}
	named, ok := unit.(string)
	if !ok {
		return time.Time{}, raise("AttributeError", "'%s' object has no attribute 'lower'", typeName(unit))
	}
	name := strings.TrimSuffix(lower(named), "s")
	if span, ok := spans[name]; ok {
		return shiftBySpan(moment, count, span)
	}
	if name != "month" && name != "year" {
		return time.Time{}, raise("ValueError", "a time unit is Second, Minute, Hour, Day, Week, Month or Year: %s", repr(unit))
	}
	return shiftByMonths(moment, count, name == "year")
}

// shiftBySpan moves moment by count spans of a fixed length.
func shiftBySpan(moment time.Time, count *big.Int, span time.Duration) (time.Time, error) {
	micros := new(big.Int).Mul(count, big.NewInt(span.Microseconds()))
	days, rest := new(big.Int).DivMod(micros, big.NewInt(microsInDay), new(big.Int))
	if !days.IsInt64() || days.Int64() > mostCInt || days.Int64() < -mostCInt-1 {
		return time.Time{}, raise("OverflowError", "Python int too large to convert to C int")
	}
	if days.Int64() > mostDays || days.Int64() < -mostDays {
		return time.Time{}, raise("OverflowError", "days=%d; must have magnitude <= %d", days.Int64(), mostDays)
	}
	// Further than any date Python has, whatever the time it is moved from.
	if days.Int64() > 3660000 || days.Int64() < -3660000 {
		return time.Time{}, raise("OverflowError", "date value out of range")
	}
	moved := moment.AddDate(0, 0, int(days.Int64())).Add(time.Duration(rest.Int64()) * time.Microsecond)
	if moved.Year() < 1 || moved.Year() > 9999 {
		return time.Time{}, raise("OverflowError", "date value out of range")
	}
	return moved, nil
}

// shiftByMonths moves moment by count months, or years: to the same day of the month, or
// the month's last day when it has no such day.
func shiftByMonths(moment time.Time, count *big.Int, years bool) (time.Time, error) {
	months := new(big.Int).Set(count)
	if years {
		months.Mul(months, big.NewInt(12))
	}
	months.Add(months, big.NewInt(int64(moment.Month())-1))
	yearsOn, month := new(big.Int).DivMod(months, big.NewInt(12), new(big.Int))
	year := yearsOn.Add(yearsOn, big.NewInt(int64(moment.Year())))
	day := min(moment.Day(), daysIn(year, int(month.Int64())+1))
	if !year.IsInt64() || year.Int64() > mostCInt || year.Int64() < -mostCInt-1 {
		return time.Time{}, raise("OverflowError", "Python int too large to convert to C int")
	}
	if year.Int64() < 1 || year.Int64() > 9999 {
		return time.Time{}, raise("ValueError", "year %d is out of range", year.Int64())
	}
	hour, minute, second := moment.Clock()
	return time.Date(int(year.Int64()), time.Month(month.Int64()+1), day, hour, minute, second, moment.Nanosecond(), moment.Location()), nil
}
