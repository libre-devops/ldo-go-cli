package logicapps

import (
	_ "embed" // the schema file is built into the binary
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// Logic Apps' own JSON Schema of a workflow definition, corrected for what the runtime
// takes, to check definitions against.
//
// Microsoft publishes the schema of the Workflow Definition Language (2016-06-01) under the
// MIT licence, in Azure/logicapps-migration-agent. This package carries it corrected
// (workflow-definition.schema.json, the Python ldo's file byte for byte, which its
// scripts/wdl_corrections.py writes from Microsoft's file in its third_party/logic-apps),
// with Microsoft's notice in its $comment. The corrections:
//
//   - a value the schema lists (an action's type, a retry policy's, a variable's ...) is
//     taken in lower case too, as Microsoft's own examples write some of them;
//   - a number, or true or false, may be an expression (@parameters('retries')), as the
//     schema already allows of some;
//   - an HTTP sign-in may be a managed identity (ManagedServiceIdentity), and an action may
//     run JavaScript (JavaScriptCode), both newer than the schema;
//   - the actions inside a loop, a condition, a switch and a scope are checked as actions,
//     where the schema checked none of them;
//   - an action's type is checked by the form for it alone, so a misspelt type is named
//     once, with the type meant;
//   - a key the schema misspells (descripton) is put right.
//
// To check a definition, and to give the file to an editor:
//
//	problems := logicapps.WDLSchema().Check(document.Definition)
//	text := logicapps.WDLText()

// WDLName is what messages call the schema.
const WDLName = "Logic Apps' workflow definition schema"

// WDLFile is the file the package carries the schema in.
const WDLFile = "workflow-definition.schema.json"

//go:embed workflow-definition.schema.json
var wdlText string

// WDLText is the corrected schema, as the package carries it.
func WDLText() string { return wdlText }

// WDLDocument is the corrected schema, as JSON reads it: a new copy each time, so a
// caller may change what it is given.
func WDLDocument() any {
	document, err := jsontext.Loads(wdlText)
	if err != nil {
		// The file is built in, and a test reads it: only a broken build gets here.
		panic(WDLFile + " is not JSON: " + err.Error())
	}
	return document
}

var wdlSchema = sync.OnceValue(func() *jsonschema.Schema {
	schema, err := jsonschema.New(WDLDocument(), WDLName)
	if err != nil {
		panic(WDLFile + " cannot be used: " + err.Error())
	}
	return schema
})

// WDLSchema is the corrected schema, to check definitions with; read once.
func WDLSchema() *jsonschema.Schema { return wdlSchema() }
