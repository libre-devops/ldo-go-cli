package coverage

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The gaps a module leaves on purpose: its .schema-coverage.yaml, which lists each argument
// or block it does not expose, with the reason.
//
//	exclusions:
//	  - path: aws_lb.access_logs.prefix
//	    reason: The bucket's own policy decides the prefix.
//
// A path is the resource type, then the argument or block, with nested blocks separated by
// dots. It names no resource, so two resources of one type share their exclusions.

// File is the name of a module's exclusions file.
const File = ".schema-coverage.yaml"

const exclusionHint = "write each as a path (the resource type, then the argument or block) and a reason"

// ReadExclusions is the reason for each path folder excludes, by the path: empty when it has
// no file, or a file that lists none. An Input error when the file cannot be read as YAML, or
// an entry has no path or no reason.
func ReadExclusions(folder string) (map[string]string, error) {
	found := map[string]string{}
	path := filepath.Join(folder, File)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return nil, errs.Inputf("cannot read %s: %s", path, textfiles.OSFault(err, path))
	}
	text, fault := textfiles.Decode(data)
	if fault != "" {
		return nil, errs.Inputf("cannot read %s: %s", path, fault)
	}
	document, err := firstDocument(path, text)
	if err != nil {
		return nil, err
	}
	whole, _ := document.(yamltext.Ordered)
	listed, _ := whole.Get("exclusions")
	entries, isList := listed.([]any)
	if !isList && !empty(listed) {
		return nil, errs.Inputf("%s: exclusions is not a list", path).WithHint("%s", exclusionHint)
	}
	for _, entry := range entries {
		name, reason, err := exclusion(path, entry)
		if err != nil {
			return nil, err
		}
		found[name] = reason
	}
	return found, nil
}

// firstDocument is the first document in text: nil when it holds nothing but comments.
func firstDocument(path, text string) (any, error) {
	parsed, err := yamlreader.Parse(text)
	var notYAML *yamlreader.NotYAMLError
	if errors.As(err, &notYAML) {
		hint := notYAML.Hint()
		if hint == "" {
			hint = exclusionHint
		}
		return nil, errs.Inputf("%s: %s", path, notYAML.Error()).WithHint("%s", hint)
	}
	if err != nil { // empty, or comments alone
		return nil, nil
	}
	return parsed.Documents[0], nil
}

// exclusion is the path and the reason of one entry.
func exclusion(path string, entry any) (name, reason string, err error) {
	given, _ := entry.(yamltext.Ordered)
	held, _ := given.Get("path")
	name, _ = held.(string)
	held, _ = given.Get("reason")
	reason, _ = held.(string)
	if name == "" || util.PythonStrip(reason) == "" {
		return "", "", errs.Inputf("%s: every exclusion needs a path and a reason: %s", path, jsontext.Dumps(entry, 0)).
			WithHint("%s", exclusionHint)
	}
	return name, reason, nil
}

// empty reports whether value is what YAML gives for nothing: no value, or an empty or zero
// one, which lists no exclusions.
func empty(value any) bool {
	switch held := value.(type) {
	case nil:
		return true
	case string:
		return held == ""
	case bool:
		return !held
	case yamltext.Ordered:
		return len(held) == 0
	case json.Number:
		number, err := held.Float64()
		return err == nil && number == 0
	}
	return value == 0.0
}
