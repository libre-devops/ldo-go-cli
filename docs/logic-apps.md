# Logic Apps

[Back to the docs](README.md)

Tooling for Consumption Logic App workflows, Sentinel playbooks among them, ported from the
LogicApps module in LibreDevOpsHelpers. Most of it reads files and never touches the network.

```bash
ldo-go logicapp check templates/                   # every .json and .json.tftpl in the folder
ldo-go logicapp check router.json --connection azuresentinel --supplied tenant_id --strict
ldo-go logicapp check dist/ --schema                # against Logic Apps' own schema too
ldo-go logicapp schema --out wdl.schema.json        # that schema, corrected, for an editor
ldo-go logicapp eval handler.json --trigger incident.json --mock HTTP_-_Read=read.json --show Compose_the_ticket
ldo-go logicapp params export.json --unsatisfied   # parameters that will have no value
ldo-go logicapp references dist/ --unwired         # connection keys used but never wired
ldo-go logicapp connections export.json            # resolved connections, managed identity or not
ldo-go logicapp order dist/                        # the deploy order, from dispatch actions
ldo-go logicapp diff dist/router.json raw/router.json
ldo-go logicapp defaults export.json --out portable.json
ldo-go logicapp rewrite export.json --replace rg-old=rg-new --out lifted.json
ldo-go logicapp export -g rg-soc-uks-dev-01 --out raw/     # deployed workflows to files
ldo-go logicapp validate export.json -g rg-soc-uks-dev-01  # Azure's verdict; nothing is deployed
```

`check` (an error, or with `--strict` any warning), `eval` (an expression a run would fail
on), `references` (an unwired key), `diff` (a difference) and `validate` (a rejection) exit 3,
so each can gate a pipeline. `validate` asks the resource provider, which type-checks the
whole definition and creates nothing.

## What the checks know

- **Shapes.** A definition arrives as the designer's code view, an ARM resource, or a bare
  template definition. A wrapper's `parameters` holds values; a bare definition's holds
  declarations. Every command unwraps first, so `diff` compares a code view with an ARM export
  of the same workflow cleanly.
- **Templates.** `.json.tftpl` files are read with their `${...}` tokens blanked, so their
  shape is checked without rendering. `$${` is the escaped literal. A token inside an
  expression is taken as a value, whatever it renders to.
- **Expressions.** Azure reads every expression when the workflow is saved, and refuses
  one it cannot read or one calling a function the language does not have
  (`InvalidTemplate`). `check` reads each one in the triggers, actions (however deep) and
  outputs, offline, and places what it finds at its line and column. See
  [Expressions](#expressions).
- **Actions.** `check` reads every action, however deeply nested, for what Azure refuses at
  deploy or what fails when the workflow runs: a `runAfter` at another level, a control or
  data action missing what its type needs, a variable written in a parallel loop, `item()`
  where nothing binds it. See [Actions](#actions).
- **Parameters.** Every declared parameter needs a value by deploy time: a `defaultValue`,
  the wrapper, `--supplied` (what your deployment passes), or for `$connections` the
  deployment itself. A SecureString or SecureObject never comes from the wrapper.
- **Connections.** A definition names each connection by a key nothing checks until the
  workflow runs. `references` finds every key used, in triggers and nested actions, and says
  whether it is wired.
- **Order.** Azure checks a Workflow dispatch action's target when the caller is saved, so a
  caller deploys after what it calls. `order` works that out from the dispatch actions.

## Actions

`check` reads every action, however deeply nested, for these, and places each at the
action, the `runAfter` entry or the value at fault. Each was found by a real defect, and a
template's unrendered `${...}` value is never judged.

| Rule | Severity | What it catches |
| --- | --- | --- |
| `runafter-not-sibling` | error | A `runAfter` naming an action inside another container, one outside its own, its own parent, or itself. Azure rejects each at deploy with `InvalidTemplate`. An If's two branches, and each Switch case, are separate collections. |
| `action-shape` | error | A Filter array (`Query`) without `from` and `where`, a Select without `from` and `select`, a Foreach without `foreach`, an If or Switch without `expression`, an Until without `expression`, `limit.count` and `limit.timeout`. A Query carrying `select` is a Select pasted in as one, and is told so. |
| `variable-write-in-parallel-loop` | warning | A variable set, appended to, incremented or decremented inside a Foreach that runs in parallel, at any depth. A Foreach runs 20 passes at a time unless `runtimeConfiguration.concurrency.repetitions` is 1 or `operationOptions` is `Sequential`, and parallel writes can be lost: a loop collecting rows can fail open. |
| `item-outside-iteration` | error | `item()` anywhere but inside a Foreach, a Filter array's `where` or a Select's `select`, where it is null at run time; `items('X')` with no Foreach X around it. |

Why each exists, and the checks still to come, are in the
[Logic App validation notes](logic-app-validation-notes.md).

## Expressions

`ldo-go logicapp check` reads each expression as Azure does: a whole value starting with `@`
(`@@` writes a literal `@`), and each `@{...}` inside text (`@@{` writes a literal `@{`).
An expression is calls, text in single quotes, numbers, `true`, `false` and `null`, then
any indexing (`body('Read')?['value'][0].id`). The functions are the 137 of Microsoft's
[functions reference](https://learn.microsoft.com/azure/logic-apps/expression-functions-reference),
and `actionBody` and `actionOutputs`, read in any case, as the engine reads them.

```text
WORKFLOW  LINE  COLUMN  SEVERITY  RULE                         MESSAGE
router    13    24      error     expression-unknown-function  actions.Comment.inputs.body.message: concatt() is not a function the workflow definition language has: did you mean concat()?
router    52    28      error     expression-syntax            actions.Scope.actions.Link.inputs.uri: cannot read @concat('a', ): a value is needed, not ")" (character 14)
router    125   28      warning   expression-deprecated        actions.Audit.inputs[0].ref: decodeBase64() is deprecated: use base64ToString() instead
```

| Rule | Severity | What it finds |
| --- | --- | --- |
| `expression-syntax` | error | an expression Azure cannot read: a missing bracket or value, text never closed, an `@{` never closed, a function named without brackets, something the language has none of (`{`, `+`, `"`) |
| `expression-unknown-function` | error | a function the language does not have, naming the one meant when one is close |
| `expression-deprecated` | warning | a function Microsoft has deprecated (`decodeBase64`, `parse`), naming the one to use |

A missing bracket is reported where the expression ends, as that is where it becomes
unreadable; the character number counts in the expression as written, `@` and all. An
action's `description` and `metadata` are notes, not evaluated, so are passed over. What
an expression gives is not worked out by `check`: a call with the wrong number of
arguments, or one given text where it needs a number, is found by Azure's own check,
`ldo-go logicapp validate`, or by running the definition offline, `ldo-go logicapp eval`.

## Running a definition offline

`validate` says an expression type-checks; it cannot say what it produces. `eval` runs the
definition offline and shows each step: its status, what it was given, and what it produced.

```text
$ ldo-go logicapp eval handler.json --trigger incident.json --mock Read=read.json --mock Create=created.json
ACTION              TYPE       STATUS     INPUTS                                                                                             OUTPUTS
------------------  ---------  ---------  -------------------------------------------------------------------------------------------------  -------------------------------------------------------------------------------------
Read                Http       Succeeded  {"method": "GET", "uri": "https://api.example.com/incidents/42"}                                   {"statusCode": 200, "body": {"title": "Phish reported", "hosts": ["web01", "web02"]}}
Compose_the_ticket  Compose    Succeeded  {"short_description": "SIR: PHISH REPORTED", "hosts": "web01, web02"}                              {"short_description": "SIR: PHISH REPORTED", "hosts": "web01, web02"}
Read_failed         Terminate  Skipped    -                                                                                                  -
Create              Http       Succeeded  {"method": "POST", "body": {"short_description": "SIR: PHISH REPORTED", "hosts": "web01, web02"}}  {"statusCode": 201, "body": {}}
4 step(s): the run Succeeded
```

- **Calls out are mocked.** Http, ApiConnection, Workflow and any other type that would reach
  the network needs `--mock NAME=FILE`. The file holds the result the action gives instead of
  running, `{"status": "Succeeded", "outputs": {"statusCode": 200, "body": {...}}}`, or a list
  of them, one per run (the last repeats), so an Until that polls can see "busy" then
  "done". A mock that says `Failed` runs the failure path. Any action can be mocked. An
  ApiConnection's `host` (its wiring) is left unevaluated.
- **Modelled actions run.** Compose, Parse JSON, Filter array, Select, Wait, Terminate, the
  variable actions, If, Switch, Scope, Foreach and Until. A Foreach runs one pass at a time,
  so the races `check` warns of are not reproduced.
- **Strict where the engine is.** `length()` of null, `join()` of a non-array, `replace()` or
  `toLower()` of null, `concat()` of a number and an index into null without `?` stop the run
  and exit 3, naming the action. `concat()` takes null as empty, and `if()`, `and()` and
  `or()` evaluate every argument, as the engine does, so the branch not taken must be
  null-safe too. A function the language does not have stops the run naming the one meant;
  one it has that is not modelled yet stops it rather than guessing, and its action can be
  mocked instead.
- **Repeatable.** `utcNow()` gives `--now`, and is an error without it; `guid()` counts up
  from one; `workflow()` gives the workflow's name and a run called `offline`. The same
  inputs always give the same output.
- **Parameters** come from the wrapper's values, then the declarations' defaults, then
  `--parameters FILE` (a JSON object), which wins. The trigger body is `--trigger FILE`.
- **Status.** A container, and the run, fail when an action in them Failed or TimedOut and
  no action ran after that failure to handle it. A Terminate ends the run with its status.
- **Skipped.** An action whose `runAfter` is not met is Skipped, and so is every action in a
  branch the run did not take (an If's other branch, a Switch's other cases) and everything
  inside a Skipped action, as Azure's run history shows them. An expression can read them
  (`actions('X')?['status']` is `Skipped`); only the first kind is listed as a step.

The engine behaviour the checks and the evaluator rest on:
[Logic App validation notes](logic-app-validation-notes.md).

## Logic Apps' own schema

Microsoft's JSON Schema of the workflow definition language (2016-06-01), the one every
definition's `$schema` names, has not changed since 2018, so it refuses much that the
runtime takes, and misses mistakes it should find. `ldo-go` ships it corrected: `--schema`
on `ldo-go logicapp check`, `--schema wdl` on `ldo-go json check` and `ldo-go yaml check`, and
`ldo-go logicapp schema` all use it, offline.

```bash
ldo-go logicapp check dist/ raw/ --schema --strict
ldo-go json check dist/logic-router.json --schema wdl   # a bare definition, as a JSON check
ldo-go logicapp schema --out wdl.schema.json            # the file, for an editor
```

```text
WORKFLOW  LINE  COLUMN  SEVERITY  RULE           MESSAGE
router    41    19      error     schema-one-of  actions.Scope.actions.Call.type: Htpp is not one of ApiConnection, ..., Xslt or JavaScriptCode: did you mean Http?
router    57    25      error     schema-enum    actions.Post.inputs.retryPolicy.type: nonee is not one of "None", Fixed or Exponential: did you mean "None"?
```

Each problem is placed at its line and column in the file as written, whichever shape it
is (code view, ARM resource or bare definition), and named by its path in the definition. A
value a Terraform template has yet to fill in (`${...}`) is passed over, as nothing can be
said of it until it is.

The corrections:

- A value the schema lists (an action's type, a retry policy's, a variable's) is taken in
  lower case too, as Microsoft's own examples write some of them (`"type": "none"`).
- A number, or true or false, may be an expression (`@parameters('retries')`).
- An HTTP sign-in may be a managed identity (`ManagedServiceIdentity`, with `audience` and
  `identity`), and an action may run JavaScript (`JavaScriptCode`), both newer than the
  schema.
- The actions inside a `Foreach`, an `If` and its `else`, a `Switch`'s cases and default, an
  `Until` and a `Scope` are checked as actions: the schema pointed them at the wrong place,
  so it checked none of them.
- An action's type is checked by the form for that type alone, so a misspelt type is named
  once, with the type meant.

The schema is still Microsoft's of 2018 in all else: an action type it has never heard of
is an error, though Azure may take it.

### Pointing an editor at it

The corrected schema is published in the repository, so an editor can read it straight
from there, with no copy to keep:

```text
https://raw.githubusercontent.com/libre-devops/ldo-go-cli/main/internal/microsoft/logicapps/workflow-definition.schema.json
```

Leave each definition's `$schema` as Microsoft's (Azure checks it), and map files to the
corrected schema in the editor instead, for VS Code in `.vscode/settings.json`:

```json
{
  "json.schemas": [
    {
      "fileMatch": ["dist/logic-*.json"],
      "url": "https://raw.githubusercontent.com/libre-devops/ldo-go-cli/main/internal/microsoft/logicapps/workflow-definition.schema.json"
    }
  ]
}
```

Swap `main` for a release's tag (`v0.14.0`) to hold to one version. VS Code checks a bare
definition this way; an export wrapping its definition (code view, ARM) is checked by
`ldo-go logicapp check --schema`, which knows where the definition sits.

### Where it comes from

Microsoft publishes the schema under the MIT licence in
[Azure/logicapps-migration-agent](https://github.com/Azure/logicapps-migration-agent), the
same schema as `schema.management.azure.com`'s once read. The corrected file here is the
Python `ldo`'s, byte for byte: its repository keeps Microsoft's file as it is, with its
licence, in
[`third_party/logic-apps`](https://github.com/libre-devops/ldo-cli/blob/main/third_party/logic-apps/README.md),
and writes the corrected file from it, saying why each correction is made. The corrected
file carries Microsoft's notice in full in its `$comment`, so the notice goes wherever the
file does; the corrections are under the MIT licence too.

