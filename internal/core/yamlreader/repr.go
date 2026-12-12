package yamlreader

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// repr is text as Python's repr writes a string: in single quotes, or in double quotes
// when it holds a single quote and no double one, with the quote, backslashes, and every
// character Python does not call printable escaped. It is util.PythonRepr for text given
// as its characters, since a value read from YAML may hold one a Go string cannot: a
// surrogate with no other half.
func repr(text []rune) string {
	quote := '\''
	if slices.Contains(text, '\'') && !slices.Contains(text, '"') {
		quote = '"'
	}
	var out strings.Builder
	out.WriteRune(quote)
	for _, char := range text {
		switch {
		case char == quote || char == '\\':
			out.WriteRune('\\')
			out.WriteRune(char)
		case char == '\t':
			out.WriteString(`\t`)
		case char == '\n':
			out.WriteString(`\n`)
		case char == '\r':
			out.WriteString(`\r`)
		case char < ' ' || char == 0x7f:
			fmt.Fprintf(&out, `\x%02x`, char)
		case char < 0x7f || unicode.IsPrint(char):
			out.WriteRune(char)
		case char <= 0xff:
			fmt.Fprintf(&out, `\x%02x`, char)
		case char <= 0xffff:
			fmt.Fprintf(&out, `\u%04x`, char)
		default:
			fmt.Fprintf(&out, `\U%08x`, char)
		}
	}
	out.WriteRune(quote)
	return out.String()
}
