# Changelog

Every change a user would notice goes under `## Unreleased`, which becomes the version's
section at a release. `ldo-go` follows the Python `ldo`: a change there that `ldo-go` takes
is noted here too.

## Unreleased

## 0.14.0

### Added

- `ldo-go azure policy`: Azure Policy offline, as the Python `ldo` has it. `aliases TYPE...
  --save FILE` fetches the aliases of resource types (each alias's path for the latest API
  version, and whether each type takes tags and a location) into a file. `eval DEFINITION
  RESOURCE` says what a definition does to each resource: the effect Azure applies,
  `compliant`, `not_applicable`, `Disabled`, or `failed` when a function fails, from the
  definition as the portal exports it, its properties or its rule, in JSON or YAML. It
  follows the modes, Microsoft's applicability rules, every operator, `[*]` aliases, field
  and value counts, the template functions a rule may call and the policy's own; with
  `--explain`, each condition with its value, result and place in the file, and the
  resource as `Modify` or `Append` would leave it; and with `--related`, the resources an
  `IfNotExists` effect looks for. `test DEFINITIONS --tests FOLDER` runs each definition's
  cases from a YAML file of its name. Both exit 3 when the definition would act, or a case
  fails. See docs/azure-policy.md.

### Changed

- The Defender tables that `ldo-go xdr detections test` and `check --action-types` know are
  the ones Microsoft's advanced hunting reference lists, as in the Python `ldo`: all 66
  (there were 41), each with the columns and types its page gives. They were taken from
  Microsoft's schemas for the copy of each table that a Sentinel workspace keeps, which is
  not Defender's own, so a rule or a test the old tables let through may be refused now:
  - Columns only a workspace has are gone: `MachineGroup` on every Device table but
    `DeviceInfo`, the `Av...` columns of `DeviceTvmInfoGathering` (they are in its
    `AdditionalFields`), and Sentinel's own columns of `IdentityInfo`, `AccountSID` among
    them. Columns the reference lists are there: `AlertEvidence.Severity`, for one.
  - JSON that Defender holds as text is a `string` column: `AdditionalFields` in the Device
    tables, `AlertEvidence` and `EmailEvents`, and `DeviceInfo.LoggedOnUsers` and
    `DeviceNetworkInfo.IPAddresses` with it. A rule reads it with `parse_json`, and a test
    gives it as text, `AdditionalFields: '{"GroupName": "Administrators"}'`: a row that
    gives a mapping there is refused, with that said.
  - Other types follow the reference: `EmailEvents.IsFirstContact` is an `int`, and `Port`
    and `DestinationPort` in the identity tables are `int`.
  - `AIAgentsInfo` is `AgentsInfo`, as Microsoft has renamed it.
  - A column that Microsoft's reference for the workspace's copy spells another way is there
    in both spellings (`Isp` and `ISP` in `CloudAppEvents` and `IdentityLogonEvents`, and nine
    more), since only a tenant can say which Defender has.

  `--tables` still puts a table of your own in place of one shipped.
- `ldo-go xdr detections check --action-types` knows six more tables have an `ActionType`
  column (`CloudDnsEvents`, `CloudPolicyEnforcementEvents`, `DataSecurityBehaviors`,
  `DataSecurityEvents`, `DisruptionAndResponseEvents` and `IdentityEvents`): a query that
  reads one is checked only when the lists given name that table too.

## 0.13.1

Everything the Python `ldo` gained from 0.9.0 to 0.13.1, so the two are level again, and
`ldo-go` takes the Python's version number from here on. Each command has the Python's
options, exit codes and output, and the same messages at the same line and column.

### Added

- `ldo-go json` is now a group, and what it did is `ldo-go json show`. `json get` takes
  values out of JSON by path (`alert.severity`, `items[0]`, `items[-1]`, `items[].name`,
  `["@odata.context"]`), so `ldo-go json get rule.json query | ldo-go xdr hunt` runs the
  query a file holds; a folder gives a table of each file's value. `json check` lists what
  stops files being JSON, and what readers lose or refuse of valid JSON (a key given twice,
  keys differing only in case, a byte order mark), each with its line and column, and exits
  3 so a build can gate on it. `json merge` lays JSON files over a base, deeply (a list
  replaced, appended, de-duplicated or merged `--lists by-key=name`) or as an RFC 7396
  merge patch (`--patch`); `--strict` refuses a key nothing before had, and `--changes`
  lists what each file changed.
- `--repair` on `json show`, `get` and `merge` fixes comments, trailing commas, single
  quotes, unquoted keys, Python's `True`, `False` and `None`, `NaN` and `Infinity` (as
  null), and documents run together, noting each fix; `--expand` unpacks JSON held in a
  string.
- `ldo-go yaml show` shows YAML tidy, or as JSON with `--json`, as a reader gets it:
  anchors and `<<` merges filled in, and values typed as YAML 1.2 types them. `yaml get`
  takes values out of it by the same paths as `json get`. `yaml check` lists what stops
  YAML files being read, and where readers disagree on what they hold, naming what
  Terraform's `yamldecode` and YAML 1.1 make of `yes`, `on`, dates, `010` and `.nan`. The
  YAML reader is `ldo-go`'s own, on the standard library alone, as the Python's is.
- `--schema FILE` on `yaml check` and `json check` checks each document against a JSON
  Schema too, placing each problem at its line and column and naming the key or value
  meant; `--schema wdl` checks a Logic App's bare definition against Logic Apps' own
  schema.
- `ldo-go logicapp check` reads every expression in a definition as Azure does when the
  workflow is saved (`expression-syntax`, `expression-unknown-function` naming the function
  meant, `expression-deprecated`), and every action, however deeply nested, for a
  `runAfter` naming an action at another level (`runafter-not-sibling`), an action missing
  what its type needs (`action-shape`), a variable written inside a Foreach that runs in
  parallel (`variable-write-in-parallel-loop`), and `item()` where nothing binds it
  (`item-outside-iteration`). It has LINE and COLUMN columns, and `line` and `column` in
  `-o json`.
- `ldo-go logicapp check --schema` checks each definition against Logic Apps' own JSON
  Schema of the workflow definition language too, corrected for what the runtime takes, in
  every shape (code view, ARM resource, bare definition, Terraform template), and
  `ldo-go logicapp schema` writes the corrected schema for an editor. It is Microsoft's
  schema, under Microsoft's MIT licence, and carries Microsoft's notice.
- `ldo-go logicapp eval` runs a definition offline and shows what each action was given and
  produced, step by step: calls out are mocked (`--mock NAME=FILE`), the control, data and
  variable actions run, and expressions are evaluated as strictly as the engine does,
  exiting 3 on the first one a real run would fail on. `utcNow()` is `--now`.
- `ldo-go xdr detections test` tests custom detection rules offline, in Microsoft's Kusto
  emulator on your own machine: each rule runs against the rows its test file gives, case
  by case, and passes when it alerts, or stays quiet, as the case says, with the columns
  Defender needs. A query the emulator refuses is one failure for the rule, at its line and
  column in the rule's file. Defender's 41 advanced hunting tables are built in; `--tables`
  adds your own.
- `ldo-go xdr detections check` checks each continuous (NRT, `frequency: PT0S`) rule
  offline against the limits Defender runs a rule continuously within; with
  `--action-types FILE`, each `ActionType` value a rule or hunt compares against Defender's
  list for the tables it reads; and with `--exclusions PATH`, each exclusion file as it is
  written and against the rules it names.
- Exclusions: `ldo-go xdr detections test --exclusions PATH` runs each rule with those in
  force appended to its query, as terraform-msgraph-xdr-custom-detection-rules 4.1.0
  deploys it.
- `ldo-go xdr hunts test` tests hunting queries kept as YAML files in the Kusto emulator,
  as `detections test` does rules.

### Changed

- The Python `ldo`'s repository is now
  [libre-devops/ldo-cli](https://github.com/libre-devops/ldo-cli), and the docs point there.
- An error from Kusto or Log Analytics now gives its specific reason (such as
  `SEM0100: 'where' operator: Failed to resolve column ...`, and a syntax error's line and
  position) rather than "Request is invalid and cannot be executed".
- JSON that is not JSON says whether `--repair` would fix it, in the Python's own words at
  the same line and column. `NaN` and `Infinity` are refused rather than passed on, and
  documents written back to back, pretty-printed, are read as several, as jq reads them.

- A command group given no command (`ldo-go entra`, `ldo-go xdr detections`) shows its
  help and exits 2, as the Python does; it exited 0. `ldo-go` alone still exits 0.
- `--help` lists the command groups, and `xdr`'s commands, in the Python's order.

### Fixed

- A key given twice is warned of, with where both are, rather than one value lost silently.
- YAML written by `ldo-go` (`json show --yaml`, `detections export`) gives a float that is
  not a number as `.nan`, `.inf` or `-.inf`, which YAML reads as a float.
- `-o csv` quotes a value as the Python's does: one that starts with a space, or holds
  `\.`, is no longer quoted, a row's one empty value is written as `""`, and a line end
  inside a value is kept as it was.
- `--sort` or `--unique` naming a column there is not says so with the name in the Python's
  quotes (`there is no 'NOPE' column`), and `-o JSON` in capitals is refused as the Python
  refuses it.
- A file that cannot be read is reported in the system's own words, as the Python reports
  it (`No such file or directory`, `Is a directory`).
- Input from `/dev/null` is read as empty input, rather than taken for a terminal.
- A value quoted in a message has every character that does not print written as an
  escape (a no-break space, a zero-width space), so that it can be seen, as the Python
  writes it.
- An engine or endpoint on this machine may be written `http://LOCALHOST`, in any case.
- `-o json` on a terminal colours its brackets as the Python does.
- An `-o html` page writes `"` and `'` as the Python's does (`&quot;`, `&#x27;`) and says
  when it was written in UTC, and `-o html` sent to `/dev/null` or another device that is
  no terminal is written there, rather than to a file opened in a browser.
- The last `error:` and `hint:` lines of a command that failed are coloured when stderr is
  a terminal and never when it is not, whatever `--colour`, `NO_COLOR` or `FORCE_COLOR`
  say, as the Python colours them.
- `logicapp check --callback-trigger ""` looks for a trigger named `""`, and finds it
  missing, as the Python does, rather than taking it for no option at all.
- `logicapp validate` names a definition it cannot find by its path as the Python writes
  it (`./a//b.json` as `a/b.json`).
- A definition holding a whole number of more than 4,300 digits is refused in the Python's
  words (`Exceeds the limit (4300 digits) for integer string conversion: ...`).
- `logicapp check` quotes a name in four of its messages as the Python does (a name
  holding a quote or a line break), and writes a parameter declared with an empty type as
  the Python does.

### Security

- Built with Go 1.27.5 and `golang.org/x/net` v0.65.0, which fix the vulnerabilities
  govulncheck finds in Go 1.27.1 (`net/http` and its HTTP/2, `crypto/tls`, `crypto/x509`,
  `encoding/json`, `mime/multipart`, `net/textproto`) and in `x/net`'s HTTP/2. The Azure
  SDK, MSAL and the other modules move to their newest minor or patch releases with them.

## 0.1.0

The first release: the Python `ldo` 0.8.1, ported to Go.

- Every command of the Python `ldo` 0.8.1: `devices`, `entra`, `intune`, `xdr` (incidents,
  detection rules and their export, the MDE Client Analyzer among them), `graph`, `azure`
  (Automation included), `keyvault`, `logs`, `pim`, `logicapp`, `snow`, `jira`,
  `confluence`, `news`, `planner`, `terraform`, `az`, `network test`, `json`, `profiles`,
  `config`, `welcome`, and the hidden `self-test`, with the same options, exit codes and
  output. Every command's JSON has the Python's keys and types.
- Signing in is pure Go, through azidentity and MSAL: `device-code` and `interactive`
  profiles need no Azure CLI, and without a `client_id` sign in as the Azure CLI's public
  client.
- The config file is the Python `ldo`'s own; sign-ins are kept in a file of `ldo-go`'s own.
- Releases carry a binary for Linux, macOS and Windows on amd64 and arm64, with
  `SHA256SUMS` and signed build provenance.

What differs from the Python `ldo`, and why, is in [docs/differences.md](https://github.com/libre-devops/ldo-go-cli/blob/main/docs/differences.md).
