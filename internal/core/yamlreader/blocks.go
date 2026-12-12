package yamlreader

import (
	"strings"
	"unicode"
	"unicode/utf16"
)

// folded is a > block's lines as one text: a line break between two lines of text becomes
// a space, unless empty lines come between them (each is a line break), or either line is
// more indented (starts with a space or tab), whose breaks are all kept.
func folded(lines []string) string {
	leading := 0
	for lines[leading] == "" {
		leading++
	}
	previous := lines[leading]
	var pieces strings.Builder
	pieces.WriteString(strings.Repeat("\n", leading))
	pieces.WriteString(previous)
	empty := 0
	for _, line := range lines[leading+1:] {
		if line == "" {
			empty++
			continue
		}
		switch {
		case moreIndented(previous) || moreIndented(line):
			pieces.WriteString(strings.Repeat("\n", empty+1))
		case empty == 0:
			pieces.WriteString(" ")
		default:
			pieces.WriteString(strings.Repeat("\n", empty))
		}
		pieces.WriteString(line)
		previous = line
		empty = 0
	}
	return pieces.String()
}

// moreIndented reports whether a block's line of text starts with a space or tab.
func moreIndented(line string) bool {
	return line[0] == ' ' || line[0] == '\t'
}

// The ways a block's text ends.
const (
	clip  = "clip"
	keep  = "keep"
	strip = "strip"
)

// chomped is a block's text with its ending as chomp says: strip keeps no final line
// break, clip one, and keep every one, the empty lines after it included. text is whether
// the block has any lines of text, ended whether the last of them ended with a line
// break, and trailing how many empty lines follow it.
func chomped(body string, text, ended bool, trailing int, chomp string) string {
	if chomp == strip {
		return body
	}
	if !text {
		if chomp == keep {
			return strings.Repeat("\n", trailing)
		}
		return ""
	}
	end := ""
	if ended {
		end = "\n"
	}
	if chomp == clip {
		return body + end
	}
	return body + end + strings.Repeat("\n", trailing)
}

// leadingSpaces is how many spaces line starts with.
func leadingSpaces(line []rune) int {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
	}
	return spaces
}

// onlySpaces reports whether line holds nothing but spaces.
func onlySpaces(line []rune) bool {
	return leadingSpaces(line) == len(line)
}

// paired is text with each surrogate pair (as a \u escape writes one) joined into the one
// character it stands for. A lone surrogate is left as it is.
func paired(text []rune) []rune {
	joined := make([]rune, 0, len(text))
	for index := 0; index < len(text); index++ {
		char := text[index]
		if utf16.IsSurrogate(char) && index+1 < len(text) {
			if pair := utf16.DecodeRune(char, text[index+1]); pair != unicode.ReplacementChar {
				joined = append(joined, pair)
				index++
				continue
			}
		}
		joined = append(joined, char)
	}
	return joined
}

// lone is text when it holds a surrogate with no other half, else nil. A Go string cannot
// hold one (it becomes U+FFFD there), so a scalar keeps these characters to be shown as
// they were written.
func lone(text []rune) []rune {
	for _, char := range text {
		if utf16.IsSurrogate(char) {
			return text
		}
	}
	return nil
}
