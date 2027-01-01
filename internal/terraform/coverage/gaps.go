package coverage

import (
	"slices"

	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
)

// A resource as a module writes it, held against what its provider has for it: the
// arguments and nested blocks it never sets, the deprecated ones it still sets, and those
// the provider does not have.
//
// An argument or block counts as set when the resource names it, whatever value it gives,
// and a dynamic block counts as the block it makes. Every block of a name is looked into by
// itself, so each has to set all of that block's arguments.

// What is found. Only Missing can be excluded, and LeftOut is counted but is no problem.
const (
	Missing    = "missing"
	Deprecated = "deprecated"
	Unknown    = "unknown"
	NoTimeouts = "no_timeouts"
	LeftOut    = "left_out"
)

const timeouts = "timeouts"

var (
	// ignored are optional and computed in every schema, and never set by a module. tags_all
	// is the AWS provider's own merge of tags and default_tags.
	ignored = []string{"id", "tags_all"}
	// Terraform's own, which no provider's schema lists.
	metaArguments = []string{"for_each", "count", "depends_on", "provider"}
	metaBlocks    = []string{"lifecycle", "provisioner", "connection"}
)

// Gap is one thing found in a resource: its Kind, and the Path of the argument or block,
// with nested blocks separated by dots.
type Gap struct {
	Kind string
	Path string
}

// Gaps is what body (a resource, or a block inside one) leaves out of, or has beyond, block,
// its place in the provider's schema: arguments in name order, then the blocks, each
// followed by what is found inside it.
func Gaps(block fields.Object, body *terraform.Body, prefix string) []Gap {
	attributes := fields.Map(block["attributes"])
	blockTypes := fields.Map(block["block_types"])
	arguments, blocks := used(body)
	// A list of objects may be written as blocks, though the schema has it as an argument.
	for _, name := range sortedKeys(blocks) {
		if _, isBlock := blockTypes[name]; !isBlock && settable(attributes[name]) {
			arguments = append(arguments, name)
			delete(blocks, name)
		}
	}
	found := argumentGaps(prefix, attributes, arguments)
	found = append(found, beyond(prefix, arguments, attributes, metaArguments)...)
	found = append(found, blockGaps(prefix, blockTypes, blocks)...)
	return append(found, beyond(prefix, sortedKeys(blocks), blockTypes, metaBlocks)...)
}

func settable(spec any) bool {
	given := fields.Map(spec)
	return fields.Bool(given["required"]) || fields.Bool(given["optional"])
}

// used is the arguments body sets, and the blocks in it by name: a dynamic block under the
// name it makes, as its content.
func used(body *terraform.Body) ([]string, map[string][]*terraform.Body) {
	blocks := map[string][]*terraform.Body{}
	for _, inner := range body.Blocks {
		if inner.Type == "dynamic" && len(inner.Labels) > 0 {
			content := &terraform.Body{}
			if given := inner.Of("content"); len(given) > 0 {
				content = &given[0].Body
			}
			blocks[inner.Labels[0]] = append(blocks[inner.Labels[0]], content)
			continue
		}
		blocks[inner.Type] = append(blocks[inner.Type], &inner.Body)
	}
	arguments := make([]string, len(body.Attributes))
	for index, attribute := range body.Attributes {
		arguments[index] = attribute.Name
	}
	return arguments, blocks
}

func argumentGaps(prefix string, attributes fields.Object, set []string) []Gap {
	var found []Gap
	for _, name := range sortedKeys(attributes) {
		if !settable(attributes[name]) || slices.Contains(ignored, name) {
			continue
		}
		deprecated := fields.Bool(fields.Map(attributes[name])["deprecated"])
		switch {
		case !slices.Contains(set, name) && deprecated:
			found = append(found, Gap{LeftOut, prefix + name})
		case !slices.Contains(set, name):
			found = append(found, Gap{Missing, prefix + name})
		case deprecated:
			found = append(found, Gap{Deprecated, prefix + name})
		}
	}
	return found
}

// beyond is the names set that the schema does not have, apart from Terraform's own, in
// order.
func beyond(prefix string, set []string, known fields.Object, meta []string) []Gap {
	var names []string
	for _, name := range set {
		if _, has := known[name]; !has && !slices.Contains(meta, name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	found := make([]Gap, len(names))
	for index, name := range names {
		found[index] = Gap{Unknown, prefix + name}
	}
	return found
}

func blockGaps(prefix string, blockTypes fields.Object, set map[string][]*terraform.Body) []Gap {
	var found []Gap
	for _, name := range sortedKeys(blockTypes) {
		inner := fields.Map(fields.Map(blockTypes[name])["block"])
		deprecated := fields.Bool(inner["deprecated"])
		bodies, isSet := set[name]
		if !isSet {
			found = append(found, Gap{absent(name, deprecated), prefix + name})
			continue
		}
		if deprecated {
			found = append(found, Gap{Deprecated, prefix + name})
		}
		if name == timeouts { // whichever of its arguments the module sets is its own choice
			continue
		}
		for _, body := range bodies {
			found = append(found, Gaps(inner, body, prefix+name+".")...)
		}
	}
	return found
}

func absent(name string, deprecated bool) string {
	switch {
	case deprecated:
		return LeftOut
	case name == timeouts:
		return NoTimeouts
	}
	return Missing
}
