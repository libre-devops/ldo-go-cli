package copilot

// Paths and addresses, as a package's files name one another.

import (
	"path"
	"strings"
)

// resolvePath is the path inside a package of a file that the file base names, and whether
// it is one: an address, an absolute path and a path that leaves the package are not.
func resolvePath(base, reference string) (string, bool) {
	if splitAddress(reference).scheme != "" || strings.HasPrefix(reference, "/") || strings.Contains(reference, `\`) {
		return "", false
	}
	folder := base[:strings.LastIndexByte(base, '/')+1]
	joined := path.Clean(folder + reference)
	// A path of two slashes is not one of one, as POSIX has it and pathlib with it.
	if strings.HasPrefix(folder, "//") && !strings.HasPrefix(folder, "///") {
		joined = "/" + joined
	}
	return joined, joined != ".." && !strings.HasPrefix(joined, "../")
}

// address is the parts of an address that a rule reads.
type address struct {
	scheme string
	path   string
	query  string
}

// splitAddress is an address's parts, as Python's urlsplit splits one: nothing is wrong
// with any text, and what has no scheme is a path.
func splitAddress(text string) address {
	text = strings.TrimLeftFunc(text, func(char rune) bool { return char <= ' ' })
	text = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(text)
	found := address{}
	if scheme, rest, has := strings.Cut(text, ":"); has && isScheme(scheme) {
		found.scheme, text = strings.ToLower(scheme), rest
	}
	text, _, _ = strings.Cut(text, "#")
	text, found.query, _ = strings.Cut(text, "?")
	if host, isAddress := strings.CutPrefix(text, "//"); isAddress {
		text = strings.TrimPrefix(host, host[:strings.IndexByte(host+"/", '/')])
	}
	found.path = text
	return found
}

func isScheme(text string) bool {
	for index, char := range text {
		letter := char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
		if !letter && (index == 0 || !strings.ContainsRune("0123456789+-.", char)) {
			return false
		}
	}
	return text != ""
}
