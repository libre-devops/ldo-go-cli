package detections

// What the Python ldo does with text, paths and values that Go's own functions do a little
// differently, so that each message and each line sent to the engine is the Python's.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	dottedCapitalI = 0x130
	capitalSigma   = 0x3a3
	smallSigma     = 0x3c3
	finalSigma     = 0x3c2
	combiningDot   = 0x307
)

// lowerChar is char in lower case, as Python's str.lower writes a character on its own
// (the dotted capital I aside, which Python writes as two), by the Unicode tables Python
// 3.13 and the Kusto engine both have, 15.1: a capital letter Unicode has added since is
// kept, as both keep it, whatever tables this was built with. A value lowered further than
// the engine lowers a column would never match it.
func lowerChar(char rune) rune {
	if unicode.Is(lateCapitals, char) {
		return char
	}
	return unicode.ToLower(char)
}

// lateCapitals is the capital letters Unicode 16 and 17 added.
var lateCapitals = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x1c89, Hi: 0x1c89, Stride: 1},
		{Lo: 0xa7cb, Hi: 0xa7cc, Stride: 1},
		{Lo: 0xa7ce, Hi: 0xa7ce, Stride: 1},
		{Lo: 0xa7d2, Hi: 0xa7d4, Stride: 2},
		{Lo: 0xa7da, Hi: 0xa7dc, Stride: 2},
	},
	R32: []unicode.Range32{
		{Lo: 0x10d50, Hi: 0x10d65, Stride: 1},
		{Lo: 0x16ea0, Hi: 0x16eb8, Stride: 1},
	},
}

// pythonLower is text in lower case as Python's str.lower writes it: each character
// lowered, the dotted capital I written as an i and a combining dot, and a capital sigma
// that ends a word as the final small sigma. strings.ToLower does neither.
func pythonLower(text string) string {
	chars := []rune(text)
	var out strings.Builder
	for index, char := range chars {
		switch char {
		case dottedCapitalI:
			out.WriteRune('i')
			out.WriteRune(combiningDot)
		case capitalSigma:
			out.WriteRune(sigmaAt(chars, index))
		default:
			out.WriteRune(lowerChar(char))
		}
	}
	return out.String()
}

// sigmaAt is the small sigma the capital one at index is written as: the final one when a
// cased letter comes before it and none comes after, whatever marks stand between
// (Unicode's Final_Sigma, as CPython reads it).
func sigmaAt(chars []rune, index int) rune {
	before := index - 1
	for before >= 0 && isCaseIgnorable(chars[before]) {
		before--
	}
	if before < 0 || !isCased(chars[before]) {
		return smallSigma
	}
	after := index + 1
	for after < len(chars) && isCaseIgnorable(chars[after]) {
		after++
	}
	if after == len(chars) || !isCased(chars[after]) {
		return finalSigma
	}
	return smallSigma
}

// isCased reports whether char has a case (Unicode's Cased).
func isCased(char rune) bool {
	return unicode.In(char, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

// midWord is the punctuation that can stand inside a word (Unicode's Word_Break MidLetter,
// MidNumLet and Single_Quote), which Go's tables do not hold.
var midWord = map[rune]bool{
	0x27: true, 0x2e: true, 0x3a: true, 0xb7: true, 0x387: true, 0x55f: true, 0x5f4: true,
	0x2018: true, 0x2019: true, 0x2024: true, 0x2027: true, 0xfe13: true, 0xfe52: true,
	0xfe55: true, 0xff07: true, 0xff0e: true, 0xff1a: true,
}

// isCaseIgnorable reports whether char is one a word's case passes over (Unicode's
// Case_Ignorable): a mark, a format character, a modifier, or punctuation inside a word.
func isCaseIgnorable(char rune) bool {
	return midWord[char] || unicode.In(char, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// slice is text[start:end] as Python slices: nothing when end is not past start, and no
// further than the text goes.
func slice(text []rune, start, end int) []rune {
	start, end = min(max(start, 0), len(text)), min(end, len(text))
	if end <= start {
		return nil
	}
	return text[start:end]
}

// Values, as the YAML reader gives them ---------------------------------------------------

// objectOf is found when it is a map, and whether it is one.
func objectOf(found any) (yamltext.Ordered, bool) {
	object, isObject := found.(yamltext.Ordered)
	return object, isObject
}

// mapping is found when it is a map, else an empty one (the Python's fields.mapping).
func mapping(found any) yamltext.Ordered {
	object, _ := objectOf(found)
	return object
}

// valueOf is object's value for key, and nil when it has none (a Python dict's get).
func valueOf(object yamltext.Ordered, key string) any {
	held, _ := object.Get(key)
	return held
}

// isText reports whether found is text with something but spaces in it.
func isText(found any) bool {
	text, isString := found.(string)
	return isString && trimSpace(text) != ""
}

// Paths, as Python's pathlib writes them --------------------------------------------------

// pathText is path as Python's pathlib writes it, which every message that names a file
// shows: with no slash doubled or at the end and no step that is only a dot, and each ..
// kept. filepath.Clean would follow a .. through a link's name.
func pathText(path string) string {
	if filepath.Separator != '/' {
		return filepath.Clean(path)
	}
	root := ""
	switch {
	case strings.HasPrefix(path, "//") && !strings.HasPrefix(path, "///"):
		root = "//"
	case strings.HasPrefix(path, "/"):
		root = "/"
	}
	steps := []string{}
	for _, step := range strings.Split(path, "/") {
		if step != "" && step != "." {
			steps = append(steps, step)
		}
	}
	if root == "" && len(steps) == 0 {
		return "."
	}
	return root + strings.Join(steps, "/")
}

// pathTexts is each of paths as pathText writes it.
func pathTexts(paths []string) []string {
	written := make([]string, len(paths))
	for index, path := range paths {
		written[index] = pathText(path)
	}
	return written
}

// nameOf is the last step of a path pathText wrote: nothing for a root or the folder
// itself.
func nameOf(path string) string {
	name := path[strings.LastIndexByte(path, filepath.Separator)+1:]
	if name == "." && path == "." {
		return ""
	}
	return name
}

// dotOf is where a file name's suffix starts, and whether it has one: at its last dot,
// when that is neither its first character nor its last.
func dotOf(name string) (int, bool) {
	dot := strings.LastIndexByte(name, '.')
	return dot, dot > 0 && dot < len(name)-1
}

// stemOf is a path's file name without its suffix (pathlib's stem).
func stemOf(path string) string {
	name := nameOf(path)
	if dot, has := dotOf(name); has {
		return name[:dot]
	}
	return name
}

// suffixOf is a path's suffix, dot included, or nothing (pathlib's suffix).
func suffixOf(path string) string {
	name := nameOf(path)
	if dot, has := dotOf(name); has {
		return name[dot:]
	}
	return ""
}

// byParts sorts paths as Python sorts them: step by step, so that a folder's files come
// before those of a folder whose name only starts with its name.
func byParts(paths []string) {
	separator := string(filepath.Separator)
	sort.SliceStable(paths, func(first, second int) bool {
		return lessParts(strings.Split(paths[first], separator), strings.Split(paths[second], separator))
	})
}

func lessParts(first, second []string) bool {
	for index := 0; index < len(first) && index < len(second); index++ {
		if first[index] != second[index] {
			return first[index] < second[index]
		}
	}
	return len(first) < len(second)
}

// isFolder and isFile say what a path names, a link followed.
func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
