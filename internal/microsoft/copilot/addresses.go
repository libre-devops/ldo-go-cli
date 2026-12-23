package copilot

// Paths and addresses, as a package's files name one another.

import (
	"net/netip"
	"path"
	"regexp"
	"strings"
)

// resolvePath is the path inside a package of a file that the file base names, and whether
// it is one: an address, an absolute path and a path that leaves the package are not.
func resolvePath(base, reference string) (string, bool) {
	if parts := splitAddress(reference); parts.scheme != "" || parts.malformed || strings.HasPrefix(reference, "/") || strings.Contains(reference, `\`) {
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
// malformed is an address whose host cannot be one, such as https://[bad.
type address struct {
	scheme    string
	path      string
	query     string
	malformed bool
}

// splitAddress is an address's parts, as Python's urlsplit splits one: what has no scheme is
// a path.
func splitAddress(text string) address {
	text = strings.TrimLeftFunc(text, func(char rune) bool { return char <= ' ' })
	text = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(text)
	found := address{}
	if scheme, rest, has := strings.Cut(text, ":"); has && isScheme(scheme) {
		found.scheme, text = strings.ToLower(scheme), rest
	}
	text, _, _ = strings.Cut(text, "#")
	text, found.query, _ = strings.Cut(text, "?")
	if rest, isAddress := strings.CutPrefix(text, "//"); isAddress {
		host := rest[:strings.IndexByte(rest+"/", '/')]
		text, found.malformed = rest[len(host):], !canBeHost(host)
	}
	found.path = text
	return found
}

// separators is the characters that stand for text with one of / ? # @ : in it (\u2100 for
// a/c), which would make a host another once it was normalised.
const separators = "\u2047\u2048\u2049\u2100\u2101\u2105\u2106\u2a74\ufe13\ufe16\ufe55\ufe56\ufe5f\ufe6b\uff03\uff0f\uff1a\uff1f\uff20"

// futureHost is a host in brackets of an IP version to come, as RFC 3986 has it.
var futureHost = regexp.MustCompile(`\A[vV][a-fA-F0-9]+\..+\z`)

// canBeHost reports whether the part of an address between its // and its path can be read,
// as Python's urlsplit has it: brackets hold an IPv6 address, with nothing but a port after
// them and at most a user before.
func canBeHost(host string) bool {
	if strings.ContainsAny(host, separators) {
		return false
	}
	if !strings.ContainsAny(host, "[]") {
		return true
	}
	if !strings.Contains(host, "[") || !strings.Contains(host, "]") {
		return false
	}
	before, bracketed, has := strings.Cut(host[strings.LastIndexByte(host, '@')+1:], "[")
	inside, after, _ := strings.Cut(bracketed, "]")
	if !has { // They are in the user's part.
		inside, _, _ = strings.Cut(before, ":")
	} else if before != "" || after != "" && after[0] != ':' {
		return false
	}
	if strings.HasPrefix(strings.ToLower(inside), "v") {
		return futureHost.MatchString(inside)
	}
	read, err := netip.ParseAddr(inside)
	return err == nil && read.Is6()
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
