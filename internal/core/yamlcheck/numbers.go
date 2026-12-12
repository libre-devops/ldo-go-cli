package yamlcheck

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// tooBig is the first whole number past Python's int_max_str_digits, which cannot be
// written in a message, as the reader refuses one in YAML 1.2.
var tooBig = new(big.Int).Exp(big.NewInt(10), big.NewInt(4300), nil)

// yaml11Whole is text, with no underscores, as the whole number YAML 1.1 makes of it; and
// false for one PyYAML cannot make a number of either (0b_ and the like), or too big.
func yaml11Whole(text string) (any, bool) {
	whole, readable := yaml11Digits(text)
	if !readable || new(big.Int).Abs(whole).Cmp(tooBig) >= 0 {
		return nil, false
	}
	return value.FromBig(whole), true
}

func yaml11Digits(text string) (*big.Int, bool) {
	digits := strings.TrimLeft(text, "+-")
	var whole *big.Int
	readable := false
	switch {
	case strings.HasPrefix(digits, "0b"):
		whole, readable = new(big.Int).SetString(digits[2:], 2)
	case strings.HasPrefix(digits, "0x"):
		whole, readable = new(big.Int).SetString(digits[2:], 16)
	case strings.Contains(digits, ":"):
		whole, readable = base60Whole(strings.Split(digits, ":"))
	case len(digits) > 1 && strings.HasPrefix(digits, "0"):
		whole, readable = new(big.Int).SetString(digits, 8)
	default:
		whole, readable = new(big.Int).SetString(digits, 10)
	}
	if !readable {
		return nil, false
	}
	if strings.HasPrefix(text, "-") {
		whole.Neg(whole)
	}
	return whole, true
}

// base60Whole is 12:30 as YAML 1.1 reads it: each part sixty times the next.
func base60Whole(parts []string) (*big.Int, bool) {
	total := new(big.Int)
	sixty := big.NewInt(60)
	for _, part := range parts {
		number, readable := new(big.Int).SetString(part, 10)
		if !readable {
			return nil, false
		}
		total.Mul(total, sixty).Add(total, number)
	}
	return total, true
}

// yaml11Real is text, with no underscores, as the float YAML 1.1 makes of it.
func yaml11Real(text string) float64 {
	sign := 1.0
	if strings.HasPrefix(text, "-") {
		sign = -1.0
	}
	digits := strings.TrimLeft(text, "+-")
	if !strings.Contains(digits, ":") {
		return sign * real(digits)
	}
	parts := strings.Split(digits, ":")
	total := real(parts[0])
	for _, part := range parts[1:] {
		// The product is rounded before the sum, as Python rounds it: a conversion keeps
		// Go from fusing the two into one step, which rounds once.
		total = float64(total*60) + real(part)
	}
	return sign * total
}

// real is digits as Python's float reads them: a number too big for a float is infinity.
func real(digits string) float64 {
	number, _ := strconv.ParseFloat(digits, 64)
	return number
}
