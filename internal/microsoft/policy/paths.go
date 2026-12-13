package policy

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Paths as Python's pathlib writes and orders them, so that a message names a file as the
// Python ldo names it.

// pathText is a path as pathlib writes it: no doubled separators, no "." steps, and no
// separator at the end.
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

// joined is name inside folder, with nothing else about either changed.
func joined(folder, name string) string {
	separator := string(filepath.Separator)
	if folder == "." {
		return name
	}
	if strings.HasSuffix(folder, separator) {
		return folder + name
	}
	return folder + separator + name
}

// nameOf is the last step of a path pathText wrote.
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
		a, b := strings.Split(paths[first], separator), strings.Split(paths[second], separator)
		for index := 0; index < len(a) && index < len(b); index++ {
			if a[index] != b[index] {
				return a[index] < b[index]
			}
		}
		return len(a) < len(b)
	})
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// filesUnder is everything under folder, at any depth, whose suffix (in lower case) is
// one of suffixes, in pathlib's order. A link to a folder is not followed.
func filesUnder(folder string, suffixes ...string) []string {
	found := []string{}
	var walk func(string)
	walk = func(inside string) {
		entries, _ := os.ReadDir(inside)
		for _, entry := range entries {
			path := joined(inside, entry.Name())
			for _, suffix := range suffixes {
				if strings.ToLower(suffixOf(path)) == suffix {
					found = append(found, path)
					break
				}
			}
			if entry.IsDir() {
				walk(path)
			}
		}
	}
	walk(folder)
	byParts(found)
	return found
}
