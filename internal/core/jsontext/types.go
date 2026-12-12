package jsontext

import "github.com/libre-devops/ldo-go-cli/internal/core/value"

// Note is something found in, or done to, JSON or YAML text: where (line and column in
// the text as given, from 1), how much it matters, which rule, and what it means.
//
// Severity is "error" (it cannot be read), "warning" (it can, but a reader may lose or
// refuse part of it) or "fixed" (a repair made).
type Note struct {
	Line     int
	Column   int
	Severity string
	Rule     string
	Message  string
}

// Parsed is the documents read, in order, each in core/value's shape, and the notes on
// them: repairs made, and warnings.
type Parsed struct {
	Documents []any
	Notes     []Note
}

// Problem is one thing a document breaks of a schema: the path to the value at fault,
// whether it is the key there that is at fault and not its value, how much it matters
// ("error" or "warning"), which rule, and a message a person can act on.
type Problem struct {
	Path     value.Path
	Key      bool
	Severity string
	Rule     string
	Message  string
}

// Checker is what checks a document against a schema. core/jsonschema's Schema is one:
// it is named here, and not there, since that package reads its schemas with this one.
type Checker interface {
	Check(document any) []Problem
}
