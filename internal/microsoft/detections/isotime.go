package detections

// A time with its date, as the Python ldo reads one a test gives: with CPython's
// datetime.fromisoformat, which takes more forms than Go's layouts do (no seconds, no
// colons, a comma before the fraction, a zone with no minutes), and a few it was never
// meant to.

import (
	"strings"
	"time"
	"unicode"
)

// isoTime is the time text gives, in UTC, and whether it gives one: a date, a T and a
// time of day, with or without a zone (UTC without). It is the Python's
// util.parse_datetime for text that starts with a date and a T, so a year before 1900 is
// no time, as Microsoft's services write "not known".
func isoTime(text string) (time.Time, bool) {
	if !startsWithDate(text) || strings.Contains(text, "\n") {
		return time.Time{}, false
	}
	text = shortFraction(text)
	if last := text[len(text)-1]; last == 'Z' || last == 'z' {
		text = text[:len(text)-1] + "+00:00"
	}
	year, month, day := number(text[0:4]), number(text[5:7]), number(text[8:10])
	clock, zone, isClock := clockOf(text[11:])
	if !isClock || year < 1900 || month < 1 || month > 12 || day < 1 || day > daysIn(year, month) ||
		clock[0] > 23 || clock[1] > 59 || clock[2] > 59 {
		return time.Time{}, false
	}
	local := time.Date(year, time.Month(month), day, clock[0], clock[1], clock[2], clock[3]*1000, time.UTC)
	moment := local.Add(-zone)
	if moment.Year() > 9999 {
		// Past the last year Python's datetime holds, where it stops with an OverflowError.
		return time.Time{}, false
	}
	return moment, true
}

// startsWithDate reports whether text starts with a date as 2026-12-01 and a T.
func startsWithDate(text string) bool {
	if len(text) < 11 || text[10] != 'T' {
		return false
	}
	for index := range 10 {
		char := text[index]
		if dash := index == 4 || index == 7; dash != (char == '-') || !dash && (char < '0' || char > '9') {
			return false
		}
	}
	return true
}

// number is the whole number digits write.
func number(digits string) int {
	total := 0
	for _, digit := range []byte(digits) {
		total = total*10 + int(digit-'0')
	}
	return total
}

// daysIn is how many days month has in year.
func daysIn(year, month int) int {
	return time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// shortFraction is text with every fraction of more than six digits cut to six: some
// Microsoft services write seven, and Python's datetime reads six.
func shortFraction(text string) string {
	chars := []rune(text)
	var out strings.Builder
	for index := 0; index < len(chars); index++ {
		out.WriteRune(chars[index])
		if end := runEnd(chars, index+1, pythonDigit); chars[index] == '.' && end-index > 7 {
			out.WriteString(string(chars[index+1 : index+7]))
			index = end - 1
		}
	}
	return out.String()
}

// pythonDigit reports whether char is a digit as Python's \d has it: of any script.
func pythonDigit(char rune) bool { return unicode.IsDigit(char) }

// clockOf is the time of day written reads as (hours, minutes, seconds and millionths of
// one) and how far ahead of UTC its zone is, as CPython's parse_isoformat_time reads
// them; false when it is not one.
func clockOf(written string) (clock [4]int, zone time.Duration, isClock bool) {
	zoneAt := strings.IndexAny(written, "Z+-")
	if zoneAt < 0 {
		clock, left := clockParts(written, 0, len(written))
		return clock, 0, left == 0
	}
	clock, left := clockParts(written, 0, zoneAt)
	if left < 0 {
		return clock, 0, false
	}
	if written[zoneAt] == 'Z' {
		return clock, 0, zoneAt+1 == len(written)
	}
	ahead, left := clockParts(written, zoneAt+1, len(written))
	zone = time.Duration(ahead[0])*time.Hour + time.Duration(ahead[1])*time.Minute +
		time.Duration(ahead[2])*time.Second + time.Duration(ahead[3])*time.Microsecond
	if written[zoneAt] == '-' {
		zone = -zone
	}
	// A zone is less than a day from UTC, either way.
	return clock, zone, left == 0 && zone > -24*time.Hour && zone < 24*time.Hour
}

// clockParts reads hours, minutes, seconds and a fraction of a second from written[start:end],
// each of two digits, with colons between or none, and says what is left: 0 for nothing, 1
// for something, and less for what cannot be read.
func clockParts(written string, start, end int) (parts [4]int, left int) {
	at := func(index int) byte {
		if index < len(written) {
			return written[index]
		}
		return 0
	}
	digits := func(index, count int) (int, bool) {
		total := 0
		for _, digit := range []byte(written[min(index, len(written)):min(index+count, len(written))]) {
			if digit < '0' || digit > '9' {
				return 0, false
			}
			total = total*10 + int(digit-'0')
		}
		return total, index+count <= len(written)
	}
	index, separated := start, true
	for part := range 3 {
		read, are := digits(index, 2)
		if !are {
			return parts, -3
		}
		parts[part] = read
		char := at(index + 2)
		index += 3
		if part == 0 {
			separated = char == ':'
		}
		switch {
		case char == '.' || char == ',':
		case index >= end && char == 0:
			return parts, 0
		case index >= end:
			return parts, 1
		case separated && char == ':':
			continue
		case !separated:
			index--
			continue
		default:
			return parts, -4
		}
		break
	}
	count := min(end-index, 6)
	read, are := digits(index, count)
	if !are || count < 1 {
		return parts, -3
	}
	for range 6 - count {
		read *= 10
	}
	parts[3] = read
	index += count
	for at(index) >= '0' && at(index) <= '9' {
		index++
	}
	if at(index) != 0 {
		return parts, 1
	}
	return parts, 0
}
