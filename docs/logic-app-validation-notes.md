# Logic App validation notes

[Back to Logic Apps](logic-apps.md)

Developer notes, not user documentation: the checks in `ldo-go logicapp check` and the offline
evaluator behind `ldo-go logicapp eval`, each written and proven while hardening a Sentinel SOAR
estate's definition gate. Every one was found by a real defect. They fit the contract
`internal/microsoft/logicapps/checks.go` already states: something the resource provider rejects, or that
deploys cleanly and fails when the workflow runs.

Sections 1 to 4 and 7 are built: the rules in `internal/microsoft/logicapps/action_checks.go`,
the evaluator in `evaluation.go`, `timestamps.go` and `simulate.go`. Each keeps why it exists here.
Section 5 is still to come, and section 6 is the engine behaviour all of them rest on.

---

## 1. `runafter-not-sibling` (error): built

**Rule.** Every `runAfter` key names a SIBLING: an action in the same `actions` collection. Never
one inside another container (wait on the container instead), never one outside the action's own
container (order the container instead), and never the action's own parent.

**Why.** The engine rejects all three at deploy with `InvalidTemplate` ("... must belong to same
level"). A reference check that only asks whether the name exists anywhere in the definition passes
them, so a definition can be clean offline and undeployable. Found on a workflow that had shipped:
two containers had swapped names and contents (an If named like a Foreach, holding a Foreach named
like an If), its filters ran after an action outside their container, and a later If ran after an
action nested inside the loop.

**Built** as `runAfterProblems` in `action_checks.go`. `ActionNodes` gives an If's
two branches, and every Switch case, their container's path, so path alone cannot say which actions
are siblings; each `ActionNode` carries `Siblings`, the collection it was declared in. A key
declared nowhere is left to a reference check (section 5), so it is reported once. The finding is
placed at the `runAfter` entry.

## 2. `action-shape` (error): built

**Rule.** Each control and data action carries the inputs its type needs:

| Type | Needs |
|---|---|
| `Query` (Filter array) | `inputs.from` and `inputs.where`, and no `inputs.select` |
| `Select` | `inputs.from` and `inputs.select` |
| `Foreach` | `foreach` |
| `If`, `Switch` | `expression` |
| `Until` | `expression`, `limit.count` and `limit.timeout` (both limits are required) |

**Why.** The engine refuses a definition missing any of them, but nothing offline did. Found on a
Select declared as a Query (from plus select, no where): the shape a hand-renamed portal paste leaves
behind. A Query carrying `select` gets a message pointing at the likely cause: "is this meant to be a
Select?".

**Built** as `shapeProblems`. Type names are matched whatever their case, and a templated value
(an unrendered `${...}`) counts as present, since what it renders to cannot be known.

## 3. `variable-write-in-parallel-loop` (warning; with `--strict`, it gates): built

**Rule.** No `SetVariable`, `AppendToArrayVariable`, `AppendToStringVariable`, `IncrementVariable` or
`DecrementVariable` inside a `Foreach` that runs in parallel, at ANY depth. Sequential is
`runtimeConfiguration.concurrency.repetitions == 1`, or `operationOptions: Sequential` (the
language's other way to say it): Foreach defaults to 20, so a loop with no setting is parallel, and a
sequential inner loop inside a parallel outer one still races.

**Why.** Variables are workflow-global and these writes are not safe under parallel repetitions: a
write can be lost. It deploys cleanly (so a warning by this package's taxonomy), and can fail OPEN:
the defect that found it appended one candidate row per device from a loop running four at a time,
and a lost row for a blocked device would have let its incident close on the permitted devices
alone. Fix: `repetitions: 1` on every loop on the way down.

**Built** as `parallelWriteProblems`, on `ActionNode.Parents` (the actions an action sits
inside) rather than path prefixes, which an action name holding `/` would fool. Every parallel loop
on the way down is named.

## 4. `item-outside-iteration` (error): built

Found as a production bug. `item()` is bound only inside a `Foreach` (any
enclosing loop) and inside a `Query`'s `where` or a `Select`'s `select`. Anywhere else it evaluates
to null. A router resolved its handler with an inline expression in a Compose that used `item()`, so
it evaluated `toLower(null)` and failed EVERY routed incident with `InvalidTemplate` at run time; the
fix was a Filter array action. The check: any string containing `item()` must be in an action with
an enclosing Foreach, or be that Query's `where` or that Select's `select`. Likewise `items('X')` must
name an enclosing Foreach.

**Built** as `iterationProblems`. Expressions are read (`ParseExpression`), not searched, so
`'item()'` inside a string literal and `@@item()` (an escaped `@`) are not findings, and a Foreach's
own `foreach` is evaluated outside it. A Query carrying `select` is reported by `action-shape` alone.
The finding is placed at the first value saying it.

## 5. Still to come

Engine contract (errors or warnings in this package's terms):

- **References.** Every `body('X')`, `outputs('X')`, `actions('X')`, `result('X')` and `items('X')`,
  and every `runAfter` key, names a declared action or trigger. A renamed action that is still
  referenced fails at run time.
- **runAfter statuses** are only `Succeeded`, `Failed`, `Skipped`, `TimedOut`.
- **parameters('x')** names a declared parameter.
- **A Request trigger names at least one `required` field.** A bare `{"type": "object"}` accepts `{}`,
  and the workflow runs on nulls.

House standards (better as an opt-in rule set than defaults):

- every trigger and action carries a `description`, at every depth;
- a caught failure terminates: a `runAfter` naming `Failed` or `TimedOut` and not `Succeeded` marks
  the failure handled and the run reports Succeeded, so a `Terminate` with `runStatus: Failed` must
  exist (Failed alongside Succeeded is tolerate-and-continue and does not count);
- an index-mapped Select (`item()?[0]`) agrees with the projection order of the KQL it reads,
  applying `project` and `project-away` in sequence.

## 6. Engine behaviour worth knowing when writing checks

- `if()`, `and()` and `or()` evaluate every argument; neither branch of an `if()` is skipped. One
  third-party report ([Kloud](https://blog.kloud.com.au/?p=41935)); consistent with live runs. So a
  null-unsafe expression in the branch not taken still fails.
- `concat()` treats null as an empty string (live evidence: entity projections that concatenate a
  missing property in the untaken branch of an `if()` run fine). Other non-strings need `string()`.
- `actions('X')?['outputs']?['body']` is null-safe where `body('X')` is not, for an HTTP call that
  produced no response. Referencing the outputs of an action that was SKIPPED (inside an If branch
  not taken) is risky; prefer to make the action always run, or read it with `actions()?[...]`.
- An action inside an Until can be read after the loop, and gives its last iteration (proven live).
  `iterationIndexes('Until')` is 0-based.
- `@{...}` interpolation works anywhere in a string, not only at its start (ServiceNow table paths
  rely on it).
- The runs list API filters on Status, StartTime and ClientTrackingId only; tracked properties are
  not a filter.
- The resource provider's validate endpoint (the one `ldo-go logicapp validate` calls,
  `.../providers/Microsoft.Logic/locations/<location>/workflows/<name>/validate`) catches structure,
  references and same-level `runAfter`, and type-checks expressions, but does not evaluate them, so it
  cannot say what an expression produces.

## 7. An offline expression evaluator: built

Validate tells you an expression parses; it cannot tell you what it produces. The evaluator does: it
reads Workflow Definition Language, evaluates it against a mocked trigger body, parameters and
action results, and runs the actions in `runAfter` order. Its first version's harness ran 538 checks
over ten create handlers' ticket text (failed reads, no response, nothing found, caps, defanging,
empty descriptions), and a live deployment then produced what it predicted.

It is deliberately **strict where the engine is**: `length()` of null, `join()` of a non-array,
`replace()` of null, `concat()` of a number and an index into null without `?` all raise.
`concat()` of null and eager `if()` follow section 6. Calls out are mocks you supply, so it never
touches the network.

**Built** as `ldo-go logicapp eval` (see [Running a definition offline](logic-apps.md#running-a-definition-offline)), on:

- `expressions.go`: reading an expression, which `check` uses too;
- `evaluation.go` and `functions.go`: the functions (anything else gives "function not modelled") and `Evaluator`,
  which holds a run's state;
- `timestamps.go`: ISO 8601 times and .NET format strings for the date functions;
- `simulate.go`: the runner. Beyond the first version it models Foreach, Switch, Scope, Parse JSON,
  Terminate and the variable actions; mocks any action, with a list of results for an action run
  more than once; and works out a container's status (Failed when a failure inside it went
  unhandled).

Over a real playbook estate's definitions it reads every expression (an unrendered `${...}` reads
as a value) and models every function they call but `listCallbackUrl()`, which needs Azure. Its 28
built definitions, every call out mocked as an empty success, each run to the end or stop on a null
the empty mocks cause, as the engine would. A misspelt function stops the run naming the function
meant, as `check` does (`expression-unknown-function`); one the language has but the evaluator does
not model yet stops it as "function not modelled", and its action can be mocked instead.
