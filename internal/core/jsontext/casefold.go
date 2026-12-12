package jsontext

import (
	"sort"
	"strings"
)

// fold is a character, and what Python's str.casefold makes of it: most often its lower
// case, and for a few more than one character (the German sharp s is "ss").
type fold struct {
	char   rune
	folded string
}

// caseFold is text with its case folded away as Python's str.casefold folds it, so that
// two keys differ only in case here exactly when they do there. Go has lower-casing and
// strings.EqualFold but no full case folding, so the table in casefold_table.go is
// Python's own, written out by testdata/casefold.py.
func caseFold(text string) string {
	var folded strings.Builder
	for _, char := range text {
		switch {
		case char >= 'A' && char <= 'Z':
			folded.WriteRune(char + 'a' - 'A')
		case char < 0x80:
			folded.WriteRune(char)
		default:
			folded.WriteString(foldOf(char))
		}
	}
	return folded.String()
}

// foldOf is what one character folds to: itself, unless the table has it.
func foldOf(char rune) string {
	at := sort.Search(len(folds), func(index int) bool { return folds[index].char >= char })
	if at < len(folds) && folds[at].char == char {
		return folds[at].folded
	}
	return string(char)
}
