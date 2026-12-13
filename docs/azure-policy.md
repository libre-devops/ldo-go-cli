# Azure Policy

[Back to the docs](README.md)

`ldo-go azure policy` evaluates Azure Policy definitions against resources on your machine, so a
rule can be written and tested before it is assigned to anything: what Azure would deny, audit
or change, and why. Only fetching aliases reads from Azure.

- [Aliases](#aliases)
- [Evaluating a definition](#evaluating-a-definition)
- [Testing definitions](#testing-definitions)
- [What is evaluated, and what is not](#what-is-evaluated-and-what-is-not)

## Aliases

A rule names a resource's properties by aliases: `Microsoft.Storage/storageAccounts/minimumTlsVersion`
reads `properties.minimumTlsVersion`. Which property an alias reads is Resource Manager's to say,
so it is never guessed: fetch the aliases of the types your rules read, once, into a file.

```sh
ldo-go azure policy aliases Microsoft.Storage/storageAccounts Microsoft.Network --save aliases.json
ldo-go azure policy aliases Microsoft.KeyVault/vaults -o tsv | grep -i purge
```

A type (`Microsoft.Storage/storageAccounts`) fetches that type; a namespace alone
(`Microsoft.Network`) fetches all its types. With `--save` they are added to the file, replacing
any of the same name and keeping the rest, so the file can grow as your rules do. Keep it beside
your tests and commit it: a change to it in a pull request is a change Microsoft made.

Each alias reads its path for the latest API version, as Azure does when it scans existing
resources. The file also records whether each type takes tags and a location, which decides
what a rule in `Indexed` mode evaluates.

An alias a rule names that is not in the file is an error that names the command to fetch it.

## Evaluating a definition

```sh
ldo-go azure policy eval deny-public-storage.json storage.json --aliases aliases.json --param effect=Deny
ldo-go azure policy eval require-tag.yaml resources.json --aliases aliases.json --params params.json --explain
az resource list -g rg-app -o json | ldo-go azure policy eval require-tag.json - --aliases aliases.json
```

The **definition** can be the whole definition (as the portal exports it, as
`az policy definition show` gives it, or as a policy library keeps it), its properties alone, or
its rule alone (`if` and `then`), in JSON or YAML. A rule alone is read as `Indexed`, as Azure
reads a definition with no mode.

The **resources** are as Resource Manager returns them: one, a list, or `az`'s `{"value": [...]}`.
Each needs its `type`; give its `id` too when the rule reads `resourceGroup()`, `subscription()`
or `fullName`, or looks for related resources.

**Parameters** come from their defaults, a file with `--params` (names and values, or Azure's
parameter file shape) and `--param NAME=VALUE`, last wins. A value is read as JSON when it is
JSON (`--param 'ports=["22","3389"]'`, `--param days=30`), and as text otherwise or when the
parameter is a String. Values are checked against each parameter's type and allowed values, as
Azure checks an assignment.

The outcome for each resource:

| Outcome | Meaning |
| --- | --- |
| `Deny`, `Audit`, `Modify`, `Append`, `AuditIfNotExists`, `DeployIfNotExists`, `DenyAction`, `Manual` | the rule matches, and Azure applies this effect |
| `compliant` | the rule applies to the resource, and does not match it |
| `not_applicable` | Azure would not evaluate the rule against this resource: its mode, or its type, name and kind conditions, leave it out; for `AuditIfNotExists` and `DeployIfNotExists`, its whole `if` is false |
| `Disabled` | the effect is Disabled, so Azure evaluates nothing |
| `failed` | a function failed (`substring` past the end, `int('ten')`): Azure fails the evaluation, which denies a request |

`--explain` adds each condition: the value it compared, its result and its line and column in the
definition's file, with the members of a `count` numbered. For `Modify` and `Append` it shows the
resource as the change would leave it (always in `-o json`, as `resource_after`).

`AuditIfNotExists` and `DeployIfNotExists` look for a related resource of `details.type` among
those given with `--related FILE`: under the resource for a child or an extension type (a
diagnostic setting), else in its resource group or subscription (`existenceScope`). One that
meets the `existenceCondition` makes the resource compliant. A related resource without an `id`
is taken to be where the rule looks.

`eval` exits 3 when the definition would act on any resource (any outcome but `compliant`,
`not_applicable` and `Disabled`), so a pipeline can gate on it.

## Testing definitions

Each definition gets a YAML file of cases with the same name, anywhere under a tests folder,
and `test` runs them all:

```sh
ldo-go azure policy test library/definitions --tests tests/definitions
ldo-go azure policy test library/definitions --tests tests/definitions --case "SSH from anywhere"
```

```yaml
# tests/definitions/network/deny-management-ports-from-internet.yaml
parameters:                # optional: values for every case
  effect: Deny
cases:
  - name: SSH from anywhere
    resource:
      type: Microsoft.Network/networkSecurityGroups/securityRules
      name: allow-ssh
      properties: {access: Allow, direction: Inbound, sourceAddressPrefix: "*", destinationPortRange: "22"}
    expect: Deny           # an effect, compliant, not_applicable or failed
  - name: SSH from the private network only
    description: why it should pass   # optional
    resource:
      type: Microsoft.Network/networkSecurityGroups/securityRules
      name: allow-ssh-internal
      properties: {access: Allow, direction: Inbound, sourceAddressPrefix: 10.0.0.0/8, destinationPortRange: "22"}
    parameters: {}         # optional: values for this case, over the file's
    related: []            # optional: what an IfNotExists effect looks for
    request: {}            # optional: what requestContext() gives
    expect: compliant
```

The aliases are read from `aliases.json` in the tests folder when it is there, or from
`--aliases`. A definition with no test file fails, and so does anything wrong in a test file,
with its line and column. `test` exits 3 when a case fails; `-o json` gives each failed case's
trace.

[libre-devops/azure-policies](https://github.com/libre-devops/azure-policies) is a policy library
laid out this way.

## What is evaluated, and what is not

Evaluated as Azure evaluates it, from Microsoft Learn's pages on the policy rule, arrays,
applicability and effects:

- the `All` and `Indexed` modes (a resource provider mode, such as `Microsoft.Kubernetes.Data`,
  is evaluated by its provider, and is refused by name)
- every operator, `allOf`, `anyOf` and `not`; field, value and count conditions; `[*]`
  aliases, nested counts and `current()`
- the template functions a policy rule may call, and the policy's own: `field`, `current`,
  `parameters`, `requestContext`, `policy`, `ipRangeContains`, `addDays` and `utcNow` (`--now`
  sets the time it gives)
- which resources a rule applies to: its mode, and its `type`, `name` and `kind` conditions
- every effect: `Append` and `Modify` (with the resource after), and the related resources of
  the `IfNotExists` effects

Not evaluated:

- `guid()` and `uniqueString()`: Azure does not publish how they work
- the functions Microsoft lists as not allowed in a policy rule (`reference`, `resourceId`,
  `list*` and the rest): refused by name, as Azure refuses the definition
- `policy()` gives the definition's id and empty assignment fields; `subscription()` gives
  the id and subscription id; `requestContext()` gives what a case's `request` says
- live state: assignments, exemptions, compliance results

Where Microsoft's pages are silent (a missing value compared with `less`, say), the reading taken
is in the [policy evaluation notes](policy-evaluation-notes.md).
