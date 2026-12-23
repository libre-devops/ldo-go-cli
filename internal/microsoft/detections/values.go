package detections

// The values a test gives for a column, as the Kusto type of the column holds them: each
// checked first, since the engine would quietly store a value of the wrong type as empty,
// and a time given as an offset back from the run's start (-10m) set when the run starts.
//
//	Typed("long", value.Whole(3))  // 3
//	Typed("datetime", "-10m")      // When{Back: 600}

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	timeHint = "write now, an offset back from now such as -10m, -2h or -1h30m, or a time with its " +
		"zone such as 2026-12-01T10:00:00Z"
	// Python's timedelta holds no more days than this, and its datetime no year past 9999.
	mostDays = 999_999_999
)

// When is a time a test gives: Back seconds before the run's start, or Fixed when that is
// set.
type When struct {
	Back  int64
	Fixed time.Time
}

// At is this time, in a run that starts at now, as Kusto reads one.
func (w When) At(now time.Time) string {
	return w.moment(now).UTC().Format("2006-01-02T15:04:05.000000Z")
}

// moment is this time, in a run that starts at now.
func (w When) moment(now time.Time) time.Time {
	if w.Fixed.IsZero() {
		return time.Unix(now.Unix()-w.Back, int64(now.Nanosecond()))
	}
	return w.Fixed
}

// misfit is why a value does not fit its column, with how to write it.
type misfit string

func (m misfit) Error() string { return string(m) }

// Typed is value from a test, as a column of the Kusto type kind holds it: an error saying
// how to write it when it does not fit. A time is a When, set when the run starts, and
// null is null in any column.
func Typed(kind string, held any) (any, error) {
	if held == nil {
		return nil, nil
	}
	if fit, known := typedAs[kind]; known {
		return fit(held)
	}
	return held, nil
}

var typedAs = map[string]func(any) (any, error){
	"string":   typedText,
	"int":      typedWhole(32),
	"long":     typedWhole(64),
	"real":     typedReal,
	"decimal":  typedReal,
	"bool":     typedBoolean,
	"datetime": typedTime,
	"guid":     typedGUID,
	"timespan": typedTimespan,
	"dynamic":  func(held any) (any, error) { return held, nil },
}

func typedText(held any) (any, error) {
	switch held.(type) {
	case string:
		return held, nil
	case yamltext.Ordered, map[string]any, []any:
		// Defender holds some JSON in a text column (a Device table's AdditionalFields),
		// which a rule reads with parse_json: the test gives what the column holds.
		return nil, misfit(`write the JSON as text, in quotes: '{"Key": "value"}'`)
	}
	return nil, misfit("put the value in quotes")
}

func typedWhole(bits uint) func(any) (any, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), bits-1)
	lowest := new(big.Int).Neg(limit)
	return func(held any) (any, error) {
		number, isWhole := value.Big(held)
		if !isWhole {
			return nil, misfit(pytext.Repr(held) + " is not a whole number")
		}
		if number.Cmp(lowest) < 0 || number.Cmp(limit) >= 0 {
			return nil, misfit(fmt.Sprintf("%s does not fit in %d bits", number, bits))
		}
		return held, nil
	}
}

func typedReal(held any) (any, error) {
	if !value.IsNumber(held) {
		return nil, misfit(pytext.Repr(held) + " is not a number")
	}
	if float, isFloat := held.(float64); isFloat && (math.IsInf(float, 0) || math.IsNaN(float)) {
		return nil, misfit("Kusto takes no infinity or nan from JSON: leave the value out")
	}
	return held, nil
}

func typedBoolean(held any) (any, error) {
	if _, isBool := held.(bool); isBool {
		return held, nil
	}
	return nil, misfit(pytext.Repr(held) + " is not true or false")
}

func typedTime(held any) (any, error) {
	written, _ := held.(string)
	text := trimSpace(written)
	notTime := misfit(pytext.Repr(held) + " is not a time: " + timeHint)
	switch {
	case text == "now":
		return When{}, nil
	case strings.HasPrefix(text, "-"):
		back, isSpan := secondsOf(text[1:])
		if !isSpan {
			return nil, notTime
		}
		return When{Back: back}, nil
	}
	fixed, isTime := isoTime(text)
	if !isTime {
		return nil, notTime
	}
	return When{Fixed: fixed}, nil
}

var unitSeconds = map[rune]int64{'d': 86400, 'h': 3600, 'm': 60, 's': 1}

// secondsOf is how many seconds 90, 90s, 15m, 2h, 1h30m or 7d is, a bare number being
// seconds, and whether text is such a span of more than none. It is util.ParseDuration,
// but for what the Python reads and that does not: a span of more than 292 years, since a
// test may give a time longer ago, and digits of any script; and it takes no sign.
func secondsOf(text string) (int64, bool) {
	written := strings.ReplaceAll(strings.ToLower(trimSpace(text)), " ", "")
	total, number := new(big.Int), new(big.Int)
	digits, units := 0, 0
	for _, char := range written {
		digit, isDigit := digitValue(char)
		size, isUnit := unitSeconds[char]
		switch {
		case isDigit:
			number.Add(number.Mul(number, big.NewInt(10)), big.NewInt(int64(digit)))
			digits++
		case isUnit && digits > 0:
			total.Add(total, number.Mul(number, big.NewInt(size)))
			number, digits = new(big.Int), 0
			units++
		default:
			return 0, false
		}
	}
	switch {
	case digits > 0 && units > 0:
		return 0, false
	case digits > 0:
		total = number
	}
	if total.Sign() < 1 || total.Cmp(big.NewInt(mostDays*86400)) > 0 {
		return 0, false
	}
	return total.Int64(), true
}

// digitValue is what a digit of any script counts for (Unicode's decimal digits, which
// stand in runs of ten from each script's zero), and whether char is one.
func digitValue(char rune) (int, bool) {
	for _, run := range unicode.Nd.R16 {
		if char >= rune(run.Lo) && char <= rune(run.Hi) {
			return int(char-rune(run.Lo)) % 10, true
		}
	}
	for _, run := range unicode.Nd.R32 {
		if char >= rune(run.Lo) && char <= rune(run.Hi) {
			return int(char-rune(run.Lo)) % 10, true
		}
	}
	return 0, false
}

func typedGUID(held any) (any, error) {
	if text, isString := held.(string); isString && isGUID(text) {
		return held, nil
	}
	return nil, misfit(pytext.Repr(held) + " is not a GUID")
}

// isGUID reports whether text is 8, 4, 4, 4 and 12 hexadecimal digits, dashes between.
func isGUID(text string) bool {
	if len(text) != 36 {
		return false
	}
	for index, char := range []byte(text) {
		dash := index == 8 || index == 13 || index == 18 || index == 23
		if dash != (char == '-') || !dash && !isHex(rune(char)) {
			return false
		}
	}
	return true
}

func typedTimespan(held any) (any, error) {
	if text, isString := held.(string); isString && isTimespan(text) {
		return held, nil
	}
	return nil, misfit(pytext.Repr(held) + " is not a timespan: write hh:mm:ss or d.hh:mm:ss")
}

// isTimespan reports whether text is a timespan as Kusto writes one: hh:mm:ss, with days
// and a dot before it, a fraction of a second after it and a minus first, each or none.
func isTimespan(text string) bool {
	chars := []rune(strings.TrimPrefix(text, "-"))
	digitsAt := func(index int) int { return runEnd(chars, index, pythonDigit) - index }
	index := 0
	// The days, when the digits that start it are followed by a dot.
	if days := digitsAt(0); days > 0 && days < len(chars) && chars[days] == '.' {
		index = days + 1
	}
	hours := min(digitsAt(index), 2)
	if hours == 0 {
		return false
	}
	index += hours
	for range 2 {
		if index >= len(chars) || chars[index] != ':' || digitsAt(index+1) < 2 {
			return false
		}
		index += 3
	}
	if index < len(chars) && chars[index] == '.' {
		fraction := min(digitsAt(index+1), 7)
		if fraction == 0 {
			return false
		}
		index += 1 + fraction
	}
	return index == len(chars)
}
