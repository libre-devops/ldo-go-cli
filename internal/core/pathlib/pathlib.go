// Package pathlib is paths as Python's pathlib writes, splits and orders them, so that
// every message and table names a file as the Python ldo names it.
package pathlib

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const separator = string(filepath.Separator)

// Text is a path as pathlib writes one: nothing doubled, no ./ in front and no / behind,
// so ./rules//a.json is rules/a.json. A .. stays, as it may cross a link.
func Text(path string) string {
	if filepath.Separator != '/' {
		path = strings.ReplaceAll(path, "/", separator)
	}
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	root := ""
	if strings.HasPrefix(rest, separator) {
		root = separator
		// POSIX keeps exactly two slashes in front apart from one, and pathlib with it.
		if separator == "/" && strings.HasPrefix(rest, "//") && !strings.HasPrefix(rest, "///") {
			root = "//"
		}
	}
	parts := []string{}
	for _, part := range strings.Split(rest, separator) {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	if text := volume + root + strings.Join(parts, separator); text != "" {
		return text
	}
	return "."
}

// Texts is each of paths as Text writes it.
func Texts(paths []string) []string {
	written := make([]string, len(paths))
	for index, path := range paths {
		written[index] = Text(path)
	}
	return written
}

// Join is name inside folder, both as Text writes them, with nothing else about either
// changed.
func Join(folder, name string) string {
	switch {
	case folder == ".":
		return name
	case strings.HasSuffix(folder, separator):
		return folder + name
	}
	return folder + separator + name
}

// Parent is the folder a path Text wrote is in: . for a name alone, and a root for itself.
func Parent(path string) string {
	name := Name(path)
	switch folder := strings.TrimSuffix(path, name); {
	case name == "":
		return path
	case folder == "":
		return "."
	case strings.Trim(folder[len(filepath.VolumeName(folder)):], separator) == "":
		return folder
	default:
		return strings.TrimSuffix(folder, separator)
	}
}

// Name is the last step of a path Text wrote: nothing for a root or the folder itself.
func Name(path string) string {
	if path == "." {
		return ""
	}
	return path[strings.LastIndexByte(path, filepath.Separator)+1:]
}

// dotOf is where a file name's suffix starts, and whether it has one: at its last dot,
// when that is neither its first character nor its last.
func dotOf(name string) (int, bool) {
	dot := strings.LastIndexByte(name, '.')
	return dot, dot > 0 && dot < len(name)-1
}

// Stem is a path's file name without its suffix.
func Stem(path string) string {
	name := Name(path)
	if dot, has := dotOf(name); has {
		return name[:dot]
	}
	return name
}

// Suffix is a path's suffix, dot included, or nothing.
func Suffix(path string) string {
	name := Name(path)
	if dot, has := dotOf(name); has {
		return name[dot:]
	}
	return ""
}

// Sort sorts paths as Python sorts them: step by step, so that a folder's files come
// before those of a folder whose name only starts with its name.
func Sort(paths []string) {
	sort.SliceStable(paths, func(first, second int) bool {
		return less(strings.Split(paths[first], separator), strings.Split(paths[second], separator))
	})
}

func less(first, second []string) bool {
	for index := 0; index < len(first) && index < len(second); index++ {
		if first[index] != second[index] {
			return first[index] < second[index]
		}
	}
	return len(first) < len(second)
}

// IsFolder reports whether path is a folder, or a link to one.
func IsFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// IsFile reports whether path is a file, or a link to one.
func IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Under is every file and folder under folder, at any depth, in no order that is said
// (Sort puts them in Python's). A link to a file is one, a link to a folder is not
// followed, and a folder that cannot be listed is passed over, as pathlib's rglob does.
func Under(folder string) []string {
	found := []string{}
	var walk func(string)
	walk = func(inside string) {
		entries, _ := os.ReadDir(inside)
		for _, entry := range entries {
			path := Join(inside, entry.Name())
			found = append(found, path)
			if entry.IsDir() {
				walk(path)
			}
		}
	}
	walk(folder)
	return found
}
