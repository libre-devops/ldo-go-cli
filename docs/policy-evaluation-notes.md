# Policy evaluation notes

[Back to Azure Policy](azure-policy.md)

Developer notes, not user documentation: how the offline evaluator behind `ldo-go azure policy eval`
and `test` reads what Microsoft Learn leaves unsaid. Everything Learn does say is followed as it
says it, and the shared cases in `internal/fakes/sharedcases/policy-eval.json` (the Python `ldo`'s, run
by its tests, LibreDevOpsHelpers' Pester tests and `ldo-go`'s Go tests alike) hold its tables: the `[*]` table for `ipRules`, the
empty and missing arrays, the applicability combinations. Each reading below is a choice: when
Azure is seen to behave otherwise, change it here, in the code and in a shared case together.

The pages read: the policy rule (definition-structure-policy-rule), arrays (author policies for
arrays), applicability (policy-applicability), effects (effect-basics and one page per effect),
and the template functions page for the functions a rule may call.

## Values

- **Missing and null are one.** A property that is absent, or present as `null`, does not
  exist (`exists: false` is true of it), equals only `null`, is in an `in` list only if the list
  holds `null`, and contains nothing. Resource Manager leaves most null properties out anyway.
- **`field()` of a missing value is empty text.** Learn's table for `field()` gives `""` for a
  missing property, though a field condition reads the same property as null. Both are
  followed, so `[empty(field('x'))]` is true of a missing `x` and `{"field": "x", "equals": ""}`
  is false.
- **A missing value is not less or greater than anything.** Learn says comparing values of
  different types fails the evaluation; it does not say what a missing value does. Failing every
  `less` on a property a resource has not set would deny it, which no rule author means, so
  `less`, `lessOrEquals`, `greater` and `greaterOrEquals` are false of a missing value. A number
  compared with text does fail.
- **Text and other values.** `equals`, `in` and `contains` compare a boolean or a number with
  text as its text, in any case: `true` equals `"true"` (Learn's own example compares
  `[less(length(field('tags')), 3)]` with `"true"`), and `1` equals `"1"`. An array or an object
  is never equal to text. Arrays compare member by member, objects key by key with keys in any
  case.
- **Ordering text.** Learn says strings compare with InvariantCultureIgnoreCase. Here they
  compare case-folded, by code point, which agrees for the ASCII that names and versions are
  written in. It can differ for some punctuation and accented letters.
- **`location`** is lower case without spaces (`East US 2` is `eastus2`) when read from the
  resource. The value it is compared with is not changed: write locations as Azure names them.

## Fields and aliases

- **An alias of another type reads nothing.** An alias belongs to the resource type it is
  listed under; read against a resource of another type it is null (or no members, with `[*]`).
  Azure resolves aliases per type, and a rule that checks `type` first never notices.
- **Paths** are names joined by dots, each with `[*]` or not. An alias whose path is anything
  else (an index, a quoted key) is refused rather than guessed.
- **`count.field`** must end in `[*]`. Inside its `where`, every `[*]` the count has bound reads
  the member being counted, outer counts' members included, so a nested count reads its own
  member's array.

## Conditions

- **`allOf` and `anyOf` stop** at the first condition that decides them. Learn does not say
  whether Azure does; a rule that relies on a later condition failing when an earlier one has
  decided is fragile either way. Guard a function that can fail with `if()`, which evaluates
  only the branch it takes, as Learn advises.
- **`like`** takes one `*`, as Learn says, and a pattern with more is refused (Azure refuses the
  definition).
- **Limits.** A value count of more than 100 members fails the evaluation, as Learn says exceeding
  a limit does. The limits on the number of counts in a rule are not checked.

## Applicability

Learn lists combinations: only `name` or only `kind` conditions apply to everything; `type` with
`name` or `kind` alone, only the type decides; `type`, `kind` and other conditions, both decide;
`type`, `name` and other conditions, both decide. Read as one rule: **the `type` conditions
always decide, and `name` and `kind` decide only beside other conditions.** That also settles
what Learn does not list: `name` or `kind` with other conditions and no `type`, they decide.
A condition that does not decide is taken as true, or false under a `not`, so it cannot make the
rule not apply. Value and count conditions, and a field named by an expression, are "other".

## Effects

- **`Modify`.** `addOrReplace` sets the value; `add` sets it only when the resource has none, and
  leaves a value already there; `remove` removes a tag (Learn: only tags can be removed). An alias
  through `[*]` sets the property on every member. An alias not marked Modifiable in the aliases
  file, or a condition that calls `field()`, `resourceGroup()` or `subscription()`, is refused, as
  Azure refuses the definition.
- **`Append`.** A `[*]` alias adds the value to the array (each member, when the value is an
  array), making the array when there is none. Any other alias sets a missing value; the same
  value already there is no change; a different one is a deny, as Learn says.
- **`AuditIfNotExists` and `DeployIfNotExists`.** A related resource counts when its type is
  `details.type`, its name (or its name with its parents') is `details.name` when one is given,
  and it is where the rule looks: under the resource (its id starts with the resource's) for a
  child type or an extension resource, else in the resource group (`resourceGroupName`, or the
  resource's own) or with `existenceScope: Subscription` the subscription. A resource or related
  resource without an id is taken to be where the rule looks, so a test case can leave ids out.
  A name is matched whole, in any case.
- **`DenyAction` and `AuditAction`.** The outcome says whether a delete request would be denied
  or audited: the rule's `if`, as for any other effect.
- **`Manual`** gives `Manual` when the rule matches; its `defaultState` is not shown.

## Functions

- `utcNow()` gives `yyyy-MM-ddTHH:mm:ss.fffffffZ` (seven decimals of a second), with no layout,
  `u`, `d`, `o`, or a layout made of `yyyy`, `MM`, `dd`, `HH`, `mm` and `ss`. Any other layout is
  refused rather than guessed. `addDays()` gives the same shape.
- `format()` reads plain `{0}` placeholders; one with a format (`{0:N2}`) is refused.
- `contains()` on text is case-sensitive, and `indexOf()`, `startsWith()` and `endsWith()` are
  not, as the template functions page says.
- `guid()` and `uniqueString()` are refused: their hashing is not published.
