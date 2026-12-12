package yamlreader

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// maxDigits is the most digits Python reads or writes in a decimal number (its default
// int_max_str_digits): a whole number past it, in any base, could not be written out as
// JSON or YAML by the Python ldo, so neither reads one.
const maxDigits = 4300

// tooBig is the first whole number of more than maxDigits digits.
var tooBig = new(big.Int).Exp(big.NewInt(10), big.NewInt(maxDigits), nil)

// ErrTooLong is a whole number of more digits than Python reads or writes in decimal:
// what CoreValue gives for one, where the Python raises a ValueError.
var ErrTooLong = errors.New("a whole number of more than " + strconv.Itoa(maxDigits) + " digits")

// The core schema's tags. ! alone means "not typed": a scalar stays a string.
var coreTags = map[string]bool{
	"!": true, "!!str": true, "!!int": true, "!!float": true, "!!bool": true, "!!null": true,
	"!!map": true, "!!seq": true,
}

const (
	corePrefix = "tag:yaml.org,2002:"
	tagHint    = "a custom tag, such as CloudFormation's !Ref or GitLab's !reference, means something " +
		"only to the tool it was written for, so it is not read"
)

// tagKind is what a tag on a scalar asks for: the kinds of text that can be one, and
// what it is.
type tagKind struct {
	kinds []string
	name  string
}

var tagKinds = map[string]tagKind{
	"!!int":   {[]string{"int"}, "a whole number"},
	"!!float": {[]string{"int", "float"}, "a number"},
	"!!bool":  {[]string{"bool"}, "true or false"},
	"!!null":  {[]string{"null"}, "null"},
}

var (
	nulls = map[string]bool{"null": true, "Null": true, "NULL": true, "~": true, "": true}
	bools = map[string]bool{
		"true": true, "True": true, "TRUE": true, "false": false, "False": false, "FALSE": false,
	}
	// Each is matched against the whole text, as the Python's fullmatch does.
	decimalForm  = regexp.MustCompile(`^[-+]?[0-9]+$`)
	octalForm    = regexp.MustCompile(`^0o[0-7]+$`)
	hexForm      = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	floatForm    = regexp.MustCompile(`^[-+]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)(?:[eE][-+]?[0-9]+)?$`)
	infinityForm = regexp.MustCompile(`^[-+]?\.(?:inf|Inf|INF)$`)
	nanForm      = regexp.MustCompile(`^\.(?:nan|NaN|NAN)$`)
)

// core is the kind (null, bool, int, float or str) and value the core schema gives text.
// The error is ErrTooLong.
func core(text string) (string, any, error) {
	if nulls[text] {
		return "null", nil, nil
	}
	if truth, found := bools[text]; found {
		return "bool", truth, nil
	}
	number, found, err := whole(text)
	if err != nil {
		return "", nil, err
	}
	if found {
		return "int", number, nil
	}
	if real, found := real(text); found {
		return "float", real, nil
	}
	return "str", text, nil
}

// whole is text as a whole number, written in decimal whatever base it was written in,
// and whether it is one.
func whole(text string) (json.Number, bool, error) {
	if decimalForm.MatchString(text) {
		if len(strings.TrimLeft(text, "+-")) > maxDigits {
			return "", false, ErrTooLong
		}
		number, _ := new(big.Int).SetString(text, 10)
		return value.FromBig(number), true, nil
	}
	base := 0
	switch {
	case octalForm.MatchString(text):
		base = 8
	case hexForm.MatchString(text):
		base = 16
	default:
		return "", false, nil
	}
	number, _ := new(big.Int).SetString(text[2:], base)
	return writable(number)
}

// writable is number, which Python reads in any length in octal or hex, but writes in
// decimal only as long as it reads one.
func writable(number *big.Int) (json.Number, bool, error) {
	if number.Cmp(tooBig) >= 0 {
		return "", false, ErrTooLong
	}
	return value.FromBig(number), true, nil
}

// real is text as a float, and whether it is one. A number too big for a float is an
// infinity, as Python's float reads it.
func real(text string) (float64, bool) {
	if floatForm.MatchString(text) {
		// Out of range is the only error left to a text of this form, and the infinity or
		// zero that comes with it is what Python gives.
		number, _ := strconv.ParseFloat(text, 64)
		return number, true
	}
	if infinityForm.MatchString(text) {
		if strings.HasPrefix(text, "-") {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	}
	if nanForm.MatchString(text) {
		return math.NaN(), true
	}
	return 0, false
}

// asFloat is a number as a float: a whole number too big for one is infinity, as 1e400
// is.
func asFloat(number any) float64 {
	found, _ := value.Float(number)
	return found
}
