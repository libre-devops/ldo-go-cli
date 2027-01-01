package policy

import "github.com/libre-devops/ldo-go-cli/internal/terraform"

// The reader of Terraform's language is the terraform package's, since the coverage check
// reads a module's own files with it too. These are its names, as this package has always
// given them.
type (
	// UnreadableError is terraform.UnreadableError.
	UnreadableError = terraform.UnreadableError
	// Value is terraform.Value.
	Value = terraform.Value
	// Attribute is terraform.Attribute.
	Attribute = terraform.Attribute
	// Body is terraform.Body.
	Body = terraform.Body
	// Block is terraform.Block.
	Block = terraform.Block
)

// white is what Python's \s matches, more than Go's does, so that both tools find the same.
const white = terraform.White

// Read is what text, a whole file, holds: terraform.Read.
func Read(text string) (*Body, error) { return terraform.Read(text) }
