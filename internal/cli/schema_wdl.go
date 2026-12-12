package cli

import (
	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/logicapps"
)

// wdlSchema is Logic Apps' own schema of a workflow definition, corrected: what --schema
// wdl checks against (the Python's microsoft.logicapps.wdl.schema()). It is built into the
// binary, so there is nothing to read and nothing to go wrong; the error is there for the
// callers that read a schema from a file the same way.
func wdlSchema() (*jsonschema.Schema, error) {
	return logicapps.WDLSchema(), nil
}
