# Changelog

Every change a user would notice goes under `## Unreleased`, which becomes the version's
section at a release. `ldo-go` follows the Python `ldo`: a change there that `ldo-go` takes
is noted here too.

## Unreleased

### Added

- `ldo-go terraform coverage` checks that a Terraform module exposes every argument and block of the
  resources it manages. Each resource in a folder's own `.tf` files is held against the schema of its
  provider, asked of terraform in a folder that is initialised already, or read from a file with
  `--schema`. It finds what is missing, a `timeouts` block a resource could have, a deprecated argument
  still set and one the provider does not have. A gap left on purpose goes in the module's
  `.schema-coverage.yaml` with its reason, and an entry that hides no gap is found too, with why. It does
  what the `schema_coverage.py` script in each Libre DevOps module did, finding the same problems with the
  same last line, needs no Python, and exits 3 when it finds anything.

## 0.24.0

### Added

- `password_command`, `client_secret_command` and `token_command`: a profile can give the command that
  prints its secret. So 1Password, Bitwarden, KeePassXC, `pass`, Azure Key Vault or a script of your own
  can keep it, on Linux, macOS and Windows, and in WSL it can be one that Windows keeps. Only your own
  config file can give one, no shell reads it, and what it prints is never shown or logged.
- `ldo-go secret list` shows these too, with the program each would run. In its JSON `command` is new, and
  `name` and `saved` are null for one.

### Fixed

- On Windows, a program called `az` in the current folder kept `ldo-go` from finding the Azure CLI. It was
  never run. So it was for `terraform`, `terraform-docs`, `tfpolicy` and `powershell`. A program is now
  looked for only in the folders that `PATH` gives in full, on every system.
- A kept ServiceNow sign-in is no longer forgotten when there is no client secret to use it with, as in a
  scheduled run without the variable.
- `ldo-go snow sign-out` and `ldo-go entra sign-out` no longer read a profile's secrets.

## 0.23.0

### Added

- `ldo-go secret set`, `get`, `list` and `delete` keep a password, an API token or a client secret in
  Windows Credential Manager, the macOS keychain or the Linux keyring. A profile names it with
  `password_keychain`, `client_secret_keychain` or `token_keychain`. The environment variable still wins
  when it is set, so pipelines need no change. Windows and macOS need nothing installed; Linux needs
  `secret-tool`. The Python `ldo` and LibreDevOpsHelpers read the same entries.
- `token_cache = "keychain"` encrypts the sign-in that is kept between commands: with Windows' own data
  protection, or under a key in the macOS keychain or the Linux keyring. It was taken before, and the
  sign-in kept in the plain file. The first command moves it out of that file, so there is no new sign-in.

### Fixed

- Access tokens are no longer kept with a `device-code` or `interactive` sign-in, as the docs say. A
  command could start with the last one's, so a role activated with `ldo-go pim activate` could take up to
  an hour to count.
- A kept sign-in that cannot be read says why and what to do, and signs you in for that command alone. It
  used to ask for a sign-in and then fail. `ldo-go snow sign-in` no longer says it was kept.
- Two commands that change the kept sign-ins at once take turns by a lock the operating system holds, so one
  left behind by a command that was stopped no longer holds up the next for a minute.

## 0.22.0

### Changed

- `ldo-go entra token graph` also says whether the token covers the Message Center, Planner, and the
  names of Entra roles and groups that `ldo-go pim` shows.
- When Graph refuses an `ldo-go pim` command, the hint names `write_areas = ["pim"]`, which listing
  requests and activating a role need.
- The docs make the app registration with the Terraform in the Python `ldo`'s repository, in place of
  Azure CLI commands. The one app serves both tools, and an app made with those commands keeps working.

### Fixed

- `ldo-go azure policy eval` and `test` check each item of a list parameter against its allowed values,
  as Azure does. They compared the list as a whole, and refused 48 of Microsoft's built-in definitions
  with their own defaults. An empty list of allowed values, which one more has, limits nothing.

## 0.21.1

### Fixed

- `ldo-go xdr detections export` writes a rule's `lookback`, `event_grouping_kind`, `incident` and
  `log_analytics_workspace_ids`, where they are not what Defender does by itself, as the Python
  `ldo` does. They were left out of the file, and
  `terraform-msgraph-xdr-custom-detection-rules` sets back what a file does not give.
- An exclusion may name the entity kinds `ai_agents`, `registry_keys` and `teams_messages`, which the
  Terraform module now maps.
- Output that cannot be written, as on a full disk, is an error that says why, with exit code 1.
  A table, JSON or a page was lost without a word, and the exit code was the command's own.
- A table on a terminal is cut to `COLUMNS` where that is set, and to 80 columns where the
  terminal does not say how wide it is, as the Python `ldo` cuts it.
- The command line on a page (`-o html`) can be given to a shell again whatever is in it. One
  with braces, `!` or a letter outside ASCII was not quoted.

## 0.21.0

### Added

- `ldo-go terraform policy`: checks Terraform policies (files ending `.policy.hcl`) and their
  tests (`.policytest.hcl`) offline, as the Python `ldo` does. `lint` finds what the Libre
  DevOps standard asks for and tfpolicy accepts a policy without, such as a policy that does
  nothing or a file whose name keeps it from being read. `validate` and `test` run tfpolicy on
  every folder that holds policies, and `test` then finds each condition and filter that could
  go wrong without a test failing. `fmt` gives the files the layout of `terraform fmt`, which
  passes over them, and with `--check` only says which would change. `check` runs them all,
  changes nothing, and puts every finding in one list. Anything found is exit code 3, so a
  pipeline can gate on it. `lint` needs no tool; the others need tfpolicy, terraform (or
  OpenTofu's `tofu`) or both on `PATH`. See docs/terraform.md.

### Fixed

- Ctrl-C while another program runs (the Azure CLI, terraform, terraform-docs) ends `ldo-go`
  with `error: interrupted` and exit code 130, as it does anywhere else. It said that the
  other program had failed, and exited 1.
- After Ctrl-C, or once another program has taken too long, `ldo-go` ends within a second. It
  waited for whatever that program had started, for as long as that ran.
- The error for another program that takes too long says how long it was given, as in
  `az account show timed out after 120s`.

## 0.20.0

`ldo-go` now takes its version from the Python `ldo` it is level with, so this one follows 0.15.0:
there is no 0.16.0 to 0.19.0.

### Added

- `ldo-go snow sir`: ServiceNow security incidents (Security Incident Response), as the Python
  `ldo` has them. `list` shows them, newest first, open ones unless `--all`, with `--mine` and
  an encoded `--query`. `fields` lists every field a security incident has as the instance
  defines it, and `choices` the values and labels of one field or all of them. `raise` raises
  one: the short description as its argument, `-d` for the description, and any other field
  with `--set FIELD=VALUE`, a choice by its value or label, a reference by its sys_id or name.
  Everything is checked against the instance before anything is sent. It sends nothing without
  `--write` (a dry run exits 3), makes the security incident once, never again after a timeout,
  and leaves alone an open one with the same short description. `snow whoami` says whether your
  roles cover reading and raising them. See docs/servicenow.md and
  docs/servicenow-sir-fields.md.
- ServiceNow sign-in with no application registry entry of your own: `sign_in = "sdk"` signs
  in in a browser through the ServiceNow SDK application the instance comes with, then takes
  the code its page shows, hidden. It needs the `sdk_support_admin` role. `public_client =
  true` signs in through an entry of your own that is a public client, with no secret.
- `ldo-go copilot validate`: checks Copilot agents offline, as the Python `ldo` does. A
  Microsoft 365 Copilot app package (a folder or a zip) is checked against Microsoft's JSON
  schemas for the versions it declares (app manifest 1.19 to 1.31, declarative agent 1.6 to
  1.9, API plugin 2.1 to 2.4, all built in) and the rules the schemas leave out. Skills
  (`SKILL.md`), Security Copilot manifests and Security Store packages are checked too, and a
  folder is searched for all of them. `--store` adds Marketplace policy 1140.9 and the
  Security Store's review. Each finding is a FAIL, WARN or INFO with its file and JSON path;
  exits 3 on a FAIL. See docs/copilot.md.
- `ldo-go copilot test`: runs the KQL in `.kql` files and Security Copilot KQL skills in the
  Kusto emulator, in the hunt test format plus two keys: `inputs`, values for the query's
  `{{Name}}` placeholders, and `output`, rows the result must hold. A query runs on
  Defender's tables or a Sentinel workspace's, by a skill's `Target`, or for a file by
  `--target`, its name (`alerts.sentinel.kql`) or the tables it names; `--tables` adds your
  own.
- `ldo-go copilot apps list` and `show`: the organisation's own apps in the Teams app catalog,
  with each version's state. `ldo-go copilot apps publish ZIP`: publishes an app package, or
  with `--update` a new version, or with `--review` submits it for review. It checks the
  package as `validate` does first, reads the catalog and leaves alone what is there already,
  and sends nothing without `--write` (a dry run exits 3). Delegated only; see
  docs/permissions.md for what it needs.
- Microsoft Sentinel's table schemas beside Defender's: 35 tables as a Log Analytics
  workspace has them. `--tables` files may also be written
  `{"MyTable": [{"name": ..., "type": ...}]}`.
- JSON Schema checks (`ldo-go json check --schema`, `ldo-go yaml check --schema`) now apply
  `propertyNames` and `dependencies`, and read lookahead, lookbehind, `\p{L}` and the other
  Unicode categories in a `pattern`.

### Changed

- A ServiceNow error says why, as the instance does in its `detail` (an access control, or the
  business rule that refused a change), where it said only "Operation Failed". A refusal by a
  business rule gets its own hint, not the one for a missing role.
- JSON nested more than 9,998 deep is said to be `Nested too deep to read`, at the start of
  its document, as the Python `ldo` now says it.
- The Defender table `DisruptionAndResponseEvents` has the columns Microsoft's reference now
  lists, read again on 2026-12-22: `DataSource` in place of `DataSources`, and `AlertId`,
  `ActionReason`, `FailureReason`, `AccountObjectId`, `ApplicationId`, `ApplicationObjectId` and
  `ServicePrincipalObjectId`. A rule, a hunt or a test that names `DataSources` is refused now, as
  Defender refuses it. No other table changed.

### Fixed

- An Azure role deactivated in the last few minutes is said to be that. Azure goes on listing it as
  assigned with no end, and will not activate it again until it stops, so `ldo-go pim activate` called
  it active already and `ldo-go pim deactivate` said it was assigned outright.
- Two commands that keep a sign-in at once on Windows both keep it. One could fail with `Access is
  denied` on the lock file the other was letting go.
- `ldo-go pim deactivate` takes a request that comes back `Revoked` as done, which is how PIM says
  that a role was given back. It called it a failure, and left the roles after it alone.
- A key vault whose firewall refuses this machine is said to be that. The hint named a missing
  permission.
- Key Vault's own words for a refusal are shown, with the address its firewall refused. Only the
  code was.
- An Entra or group role that PIM refuses to activate or deactivate says why (MFA, too soon, the
  wrong ticket). A general hint about scopes took its place.
- A ServiceNow instance written with a username or password in its address is refused. The
  username and password were dropped without a word.
- A profile with an app of its own, used for an API that app has no permission for, says so. It
  asked for another sign-in, which is refused the same way.
- `ldo-go pim requests` for Azure, and `ldo-go pim activate` with `--scope`, work on a real
  tenant. Azure refused the way they asked for your requests (`InsufficientPermissions`),
  whatever your role. `pim requests` now lists the requests for your roles, whoever made them,
  as it does for Entra roles and groups.
- A refused device code or browser sign-in says what Entra ID said, and why. It said only which
  call failed and its status.

## 0.15.0

### Added

- `ldo-go xdr pivot KIND INDICATOR...`: where an address, a file's hash or a user has been
  seen, as the Python `ldo` has it. One Advanced Hunting query looks for the indicators in
  every table with a column for that kind (`ip`, `hash` or `user`), chosen by name from the
  tables built into `ldo-go`, and lists each table and column they were seen in, with how
  many events and the first and last. It takes several indicators, stdin or a file (up to
  1000), so a list is swept with one query. An IPv4 address is also looked for as IPv6
  writes it. A table or column the tenant does not have is skipped and named, so "not seen"
  is never said of somewhere that was not searched. The default window is the last 7 days;
  `--table` narrows it, `--endpoint` searches the device tables with the Azure CLI's
  sign-in, and `--show-query` prints the KQL. See docs/defender.md.
- `ldo-go xdr incidents assign`, `status`, `classify`, `close`, `comment` and `tag`: triage
  from the command line. Each takes several incidents (arguments, stdin or a file), reads
  them, and says what it would change about each; nothing is changed without `--write`,
  and without it the command exits 3 when there is something to change. An incident already
  as asked is left alone, so a command run twice changes nothing the second time. `assign`
  gives an owner (`--to`, `--me` or `--nobody`); `status` sets active or in progress;
  `classify` records a classification with its determination, as the portal pairs them;
  `close` resolves with both and a reason; `comment` adds a comment once; `tag` adds and
  removes the tags people give. One run changes 20 incidents at most unless `--max-changes`
  raises it, a failure stops the run and says how far it got, and an incident merged into
  another is left alone. They need `SecurityIncident.ReadWrite.All` and a role such as
  Security Operator, so a profile with your own app registration. See docs/defender.md.
- `ldo-go jira assign`, `transition`, `label` and `comment`: change Jira issues from the
  command line, by the same rules as the incident commands. Each takes several issues
  (arguments, stdin or a file), reads them, and says what it would change about each;
  nothing is changed without `--write`, and without it the command exits 3 when there is
  something to change. An issue already as asked is left alone, every issue is read before
  any is changed, one run changes 20 at most unless `--max-changes` raises it, and a failure
  stops the run and says how far it got. `assign` gives issues to someone found by name or
  email among those the project can give issues to (`--to`), to you (`--me`) or to nobody
  (`--nobody`); `transition` moves them to a status by the transition their workflow has
  for it, with `--via` to choose between several, and refuses one whose screen needs a
  field; `label` adds and removes labels; `comment` adds plain text once. They need nothing
  past the API token and the project's own permission for the change. See docs/atlassian.md.
- `ldo-go pim activate` and `ldo-go pim deactivate`: activate a role you are eligible for
  through PIM, and end one you activated before its time is up. An Entra role is named by
  its name, an Azure role by its name with `--scope`, a group with `--group` (and `--owner`
  for its ownership), and one run takes several. They act for whoever is signed in and
  nobody else, and send nothing without `--write`: a dry run says what would be asked for
  and exits 3. How each role stands, and what its settings ask, is read before anything is
  sent. A role active already is left alone, and so is one whose request is waiting for
  approval; a role you are not eligible for, a duration longer than the role allows
  (`--for`, by default the longest), or no `--ticket` for a role that wants one stops the
  run with nothing sent. `--reason` is always needed to activate. A role that needs approval
  is asked for and then shows `waiting for approval`, with exit 3. `deactivate` leaves alone
  a role assigned outright and one activated less than five minutes ago, which Microsoft
  refuses. One run sends 20 requests at most (`--max-changes`), and each request is sent
  once, never again after a timeout. Microsoft checks MFA and any Conditional Access
  authentication context itself: a request refused for want of one is explained, not
  answered. No new permissions: the scopes the reading `pim` commands need cover it.
  Microsoft's reference shows the request that deactivates a role by name only, so that
  request is the least proven part. See docs/pim.md.
- `ldo-go logicapp validate` takes `--sort` and `--unique`, as the Python `ldo`'s does.

### Changed

- `ldo-go` no longer calls itself read-only: its help, the README, the security policy and
  the contributing guide say that it reads unless a command is given `--write`, and the
  security policy now covers the commands that write. One changing anything without
  `--write`, or more than `--max-changes` in one run, is in scope.
- A request that would do a thing twice if it were sent twice (an incident's or an issue's
  comment, a Planner task, a PIM request) is sent once: it is no longer sent again after a
  timeout, a dropped connection or a 5xx answer, only after a 429 or a 401, which mean it
  was not taken. The error says it was not sent again, so look before repeating it.
- The note after `ldo-go pim approvals` says that `ldo-go` does not approve requests, where
  it said that `ldo-go` only reads.

### Fixed

- `ldo-go xdr timeline --since 30d` no longer warns that the window is past the 30 days
  Advanced Hunting keeps: the window is taken a moment before it is checked, and that
  moment made it look older than 30 days.
- A Jira error that names a field (`assignee: ...`) now shows it; before, only Jira's
  general messages were shown, and an error with none read as its HTTP status alone.
- `ldo-go pim settings` given the name of a role two definitions share now takes the first as
  Graph lists them, as the Python `ldo` does; before, it took either from one run to the
  next.
- `ldo-go logicapp eval` no longer stops when an expression reads `actions()`, `body()` or
  `outputs()` of an action in a branch the run did not take, as the Python `ldo` does now.
  Every action in an If's other branch, in a Switch's cases not chosen (and its default,
  when a case was), and inside an action that was itself Skipped, is now Skipped, as Azure's
  run history shows it, so it reads as any Skipped action does: `actions('X')?['status']`
  is `Skipped`, and `body('X')` stops, since a Skipped action gave no outputs. A failure
  exit that reads how every step ended can now be run offline.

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
