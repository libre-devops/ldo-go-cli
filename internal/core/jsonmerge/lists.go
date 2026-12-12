package jsonmerge

import (
	"fmt"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// ListModes is the names of the list modes, as typed: by-key takes a field, by-key=name.
var ListModes = []string{"replace", "append", "unique", "by-key"}

// The list modes, in ListModes' order: replacing is the zero value.
const (
	replaceLists = iota
	appendLists
	uniqueLists
	byKeyLists
)

// modeNames is each mode's name, kept apart from ListModes, which a caller could change.
var modeNames = [...]string{replaceLists: "replace", appendLists: "append", uniqueLists: "unique", byKeyLists: "by-key"}

// Lists is what a deep merge does when a list meets a list: replace it (the default, and
// the zero value), append the later list's items, add only the unique ones (by value), or
// merge items by key: an object whose key field matches one already there merges into it,
// and any other item is added at the end. Two are the same when == says so.
type Lists struct {
	mode int
	key  string
}

// Mode is the mode's name: one of ListModes.
func (l Lists) Mode() string {
	return modeNames[l.mode]
}

// Key is the field items are matched on, and whether the mode is by-key, which alone has
// one.
func (l Lists) Key() (string, bool) {
	return l.key, l.mode == byKeyLists
}

// ParseLists is replace, append, unique or by-key=FIELD, as typed: the Python's
// Lists.parse. An Input error says what would do.
func ParseLists(text string) (Lists, error) {
	mode, key, _ := strings.Cut(text, "=")
	if mode == "by-key" && isField(key) {
		return Lists{mode: byKeyLists, key: key}, nil
	}
	if found := modeNamed(mode); found >= 0 && found != byKeyLists && key == "" {
		return Lists{mode: found}, nil
	}
	return Lists{}, errs.Inputf("cannot merge lists by %s", util.PythonRepr(text)).
		WithHint("use replace, append, unique, or by-key=FIELD (such as by-key=name)")
}

// NewLists is the list mode named mode, with the field to match on for by-key and nil
// for any other: the Python's Lists(mode, key). A mode there is not, a by-key with no
// key and a key with another mode are the caller's mistake, not the person's, so the
// error is a plain one and not one of errs', as the Python's ValueError is not one of its
// own. What a person types is read by ParseLists.
func NewLists(mode string, key *string) (Lists, error) {
	found := modeNamed(mode)
	if found < 0 || (found == byKeyLists) != (key != nil) {
		shown := "None"
		if key != nil {
			shown = util.PythonRepr(*key)
		}
		return Lists{}, fmt.Errorf("no list mode %s with key %s: see Lists.parse", util.PythonRepr(mode), shown)
	}
	if key == nil {
		return Lists{mode: found}, nil
	}
	return Lists{mode: found, key: *key}, nil
}

// modeNamed is which of the list modes name is, and -1 when it is none.
func modeNamed(name string) int {
	for index, mode := range modeNames {
		if mode == name {
			return index
		}
	}
	return -1
}

// isField reports whether text can be the field by-key matches on: a plain name, as a
// path writes one, with no = in it. A path writes a key as it is only when it is plain.
func isField(text string) bool {
	return !strings.Contains(text, "=") && fieldpaths.KeyPath("", text) == text
}
