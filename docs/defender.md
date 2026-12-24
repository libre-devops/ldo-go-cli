# Defender XDR

[Back to the docs](README.md)

## Machines, alerts and vulnerabilities

```bash
ldo-go xdr machines web01 web02 --all-records      # onboarding, health, last seen, tags, device group
ldo-go xdr stale --older-than 30d                  # machines Defender has not seen lately
ldo-go xdr alerts --since 24h --severity medium
ldo-go xdr alerts --device web01 --include-resolved
ldo-go xdr vulns web01 --severity high
ldo-go xdr indicators                              # custom indicators of compromise
```

## Hunting

```bash
ldo-go xdr hunt "DeviceInfo | take 10"
ldo-go xdr hunt "EmailEvents | where Timestamp > ago(1d) | take 50" --timespan 7d
ldo-go xdr hunt --file queries/failed-logons.kql -o csv > failed-logons.csv
ldo-go xdr hunt "DeviceInfo | take 10" --endpoint  # the device tables, with the Azure CLI's sign-in
```

`xdr hunt` (and `graph hunt`, the same thing) runs through Microsoft Graph, which covers every
Defender XDR table: devices, email, identity, cloud apps and alerts. It needs
`ThreatHunting.Read.All`, which the Azure CLI's token never has: use a profile with
[your own app registration](authentication.md#your-own-app-registration). `--endpoint` uses the
Defender for Endpoint API instead: device tables only, but your Defender role is enough.

## A device's timeline

```bash
ldo-go xdr timeline web01 --since 6h
ldo-go xdr timeline web01.corp.example --from 2026-09-24T09:00 --to 2026-09-24T12:30
ldo-go xdr timeline web01 --today --type process,network --endpoint
ldo-go xdr timeline web01 --since 2h -o csv > web01-timeline.csv
ldo-go xdr timeline web01 --type logon --show-query   # the KQL, to run or change yourself
```

**Defender has no API for the device timeline.** The timeline page in the portal reads an
internal service of the portal's own, which Microsoft neither documents nor supports, and
which accepts no token an app registration or the Azure CLI can get. Tools that call it
borrow a browser's session, which `ldo-go` will not do.

What it can do is ask Advanced Hunting, which holds the events the timeline is drawn from,
in its device tables. `xdr timeline` runs one query over them for one device and one window
of time, and lists the events newest first, each as TIME, TYPE, ACTION, ACCOUNT, PROCESS and
DETAIL:

| `--type` | Table | DETAIL |
| --- | --- | --- |
| `process` | `DeviceProcessEvents` | the command line |
| `network` | `DeviceNetworkEvents` | the remote address and port, and URL, or what is listening |
| `file` | `DeviceFileEvents` | the file's path |
| `registry` | `DeviceRegistryEvents` | the key, and the value set |
| `logon` | `DeviceLogonEvents` | the logon type, and where from |
| `image-load` | `DeviceImageLoadEvents` | the DLL or library loaded |
| `other` | `DeviceEvents` | antivirus detections, exploit protection and the rest |
| `alert` | `AlertEvidence` and `AlertInfo` | the alert's title, its severity as the ACTION |

How it differs from the portal's timeline:

- **30 days.** Advanced Hunting keeps 30 days of device events; the portal reaches further
  back. A window older than that is warned about, since those events are not there.
- **The newest 1000 by default.** A query returns at most 100,000 rows, and each one counts
  against the tenant's hunting quota. A busy server writes thousands of events an hour, so
  narrow the window or `--type` before you raise `--limit`; a timeline that stopped short
  says so.
- **Just the events.** What the portal adds on top (events flagged on the timeline, grouped
  related events, techniques shown inline) is not in the tables.
- **One name, maybe more than one device.** A rebuilt server keeps its name and gets a new
  id. When events come from more than one device, it says so, and `-o json` has each event's
  `device_id`. A host name on its own (`web01`) also finds `web01.corp.example`, never
  `web010`.

Times show in local time; `-o json` has them in UTC, as the tables keep them. Like `xdr
hunt`, it goes through Graph (`ThreatHunting.Read.All`) unless you pass `--endpoint`, which
works with the Azure CLI's sign-in. The Defender for Endpoint API has the device tables but
not the alert ones, so with `--endpoint` alerts are left out (a note says so), and `--type
alert --endpoint` is refused. `--from` and `--to` take a day, or a day and a time (local, or
UTC with a `Z`); `--today`, `--yesterday` and `--since` work too.

## Pivoting on an indicator

```bash
ldo-go xdr pivot ip 203.0.113.7
ldo-go xdr pivot hash 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
ldo-go xdr pivot user alice@contoso.example --since 30d
ldo-go xdr pivot ip -f iocs.csv --column ip -o csv > seen.csv   # sweep a list
ldo-go xdr pivot ip 203.0.113.7 --table DeviceNetworkEvents,EmailEvents
ldo-go xdr pivot ip 203.0.113.7 --show-query   # the KQL, to run or change yourself
```

Handed an address, a file's hash or a user, the first question is where it has been seen.
`xdr pivot` answers it with one Advanced Hunting query over every table that has a column for
that kind of value, and lists each place it was seen: INDICATOR, TABLE, COLUMN, EVENTS, FIRST
SEEN and LAST SEEN, each indicator's newest first. A note says how many of the indicators
were seen, how many columns of how many tables were searched, and which were seen nowhere.

| Kind | What it takes | Where it looks |
| --- | --- | --- |
| `ip` | an IPv4 or IPv6 address | every text column whose name ends `IP`, `IPv4`, `IPv6` or `IPAddress` (`RemoteIP`, `LocalIP`, `SenderIPv4`, `IPAddress`), and a device's `IPAddresses` |
| `hash` | an MD5, SHA-1 or SHA-256 hash, told apart by its length | the columns ending `MD5`, `SHA1` or `SHA256` (`SHA256`, `InitiatingProcessSHA256`), for the lengths given |
| `user` | a user principal name | the columns ending `Upn` (`AccountUpn`, `InitiatingProcessAccountUpn`, `TargetAccountUpn`) |

The columns are not a list kept by hand: they are chosen by name from the
[tables built into `ldo-go`](#testing-custom-detections-offline), which are Microsoft's
advanced hunting reference, so a table Microsoft adds is searched once `ldo-go` has it.
`--show-query` shows every table and column a run would search.

- **Several at once.** Give indicators as arguments, comma-separated, on stdin (`-`), or from
  a file with `-f` (and `--column`, `--sheet` and `--where` for a CSV or a workbook), up to
  1000 in a run. One query looks for them all, so sweeping a list of indicators costs the
  tenant's hunting quota once.
- **An address, however it is written.** Device events hold some IPv4 addresses as IPv6
  writes them, so `203.0.113.7` is also looked for as `::ffff:203.0.113.7`, and counted as
  one. An IPv6 address is looked for in its short form. Hashes and users match whatever
  their case. A range (`10.0.0.0/8`) is not searched.
- **Not seen means searched and not found.** A table comes with a product a tenant may not
  have, and one name the service does not know fails a whole query. So each table is
  searched on its own, a missing one is skipped, and the tables and columns the tenant does
  not have are named: a note for tables, a warning for columns, since a column the reference
  lists and the tenant lacks is a surprise. When none of the tables are there the command
  fails, and never says "not seen".
- **Seven days by default.** Every table is read once, so the default window is the last 7
  days; `--since 30d` reaches all Advanced Hunting keeps, and `--from`, `--to`, `--today` and
  `--yesterday` work as they do for a timeline. A query may run for 200 seconds: on a large
  tenant, narrow the window or name tables with `--table` if it does not finish.
- **What is left out.** Columns that hold several values in their own shape are not searched
  (`DeviceNetworkInfo`'s `DefaultGateways` and `DnsAddresses`, `CloudStorageAggregatedEvents`'
  `Md5Hashes`), nor a certificate's `SignerHash`. A user's mail is another kind of value
  (`SenderFromAddress`, `RecipientEmailAddress`), so `EmailEvents` is not searched for a user.

Like `xdr hunt`, it goes through Graph (`ThreatHunting.Read.All`) unless you pass
`--endpoint`, which works with the Azure CLI's sign-in and searches the device tables alone:
a note names the tables left out. Times show in local time; `-o json` has them in UTC, with
each sighting's `kind` (for a hash, `md5`, `sha1` or `sha256`).

The Python `ldo`'s `xdr pivot` and LibreDevOpsHelpers' `Invoke-LdoDefenderPivot` (from
PowerShell, through Graph) do the same: each reads the indicators the same way, writes the
same query and reads the reply the same way, and the three meet the same cases
(`internal/fakes/sharedcases/pivot.json`).

## Incidents, Sentinel's included

In the unified security operations platform, Sentinel's incidents land in the same queue as
Defender's, so these read both:

```bash
ldo-go xdr incidents top                           # today's open incidents, most severe first
ldo-go xdr incidents top --severity high -n 20
ldo-go xdr incidents latest --source sentinel      # the newest, any status, last 30 days
ldo-go xdr incidents list --from 2026-09-01 --to 2026-09-24
ldo-go xdr incidents list --from 2026-09-24T09:00 --to 2026-09-24T12:00   # or between times
ldo-go xdr incidents list --yesterday --status resolved
ldo-go xdr incidents list --since 6h --updated     # updated, not created, in the last 6 hours
ldo-go xdr incidents summary --since 7d            # counts by severity, status and source
ldo-go xdr incidents show 12345                    # alerts, devices, users and the portal link
```

| Option | Values |
| --- | --- |
| window | `--today`, `--yesterday`, `--since 7d`, or `--from` and `--to` (a day, `YYYY-MM-DD`, `today` or `yesterday`, whole; or a moment, `YYYY-MM-DDTHH:MM`, local or with a `Z` for UTC); `--updated` windows on the last update |
| `--status` | `open`, `active`, `in-progress`, `awaiting-action`, `resolved`, `redirected`, `all` (repeatable) |
| `--severity` | at least `informational`, `low`, `medium` or `high` |
| `--source` | `sentinel`, `endpoint`, `identity`, `office`, `cloud-apps`, `cloud`, `xdr`, `entra`, `app-governance`, `dlp`, `insider-risk` (repeatable) |
| `-n`, `--limit` | how many |

Incidents need `SecurityIncident.Read.All` (the Azure CLI's token never has it) and a role
such as Security Reader. A Sentinel workspace not onboarded to the Defender portal keeps its
incidents to itself: read its `SecurityIncident` table with `ldo-go logs query`.

### Changing incidents

Six commands change incidents, and none of them changes anything without `--write`:

```bash
ldo-go xdr incidents assign 12345 12346 --me                  # says what it would change
ldo-go xdr incidents assign 12345 12346 --me --write          # and now changes it
ldo-go xdr incidents assign 12345 --to ana@corp.example --write
ldo-go xdr incidents assign 12345 --nobody --write
ldo-go xdr incidents status 12345 --to in-progress --write    # or active, which reopens one
ldo-go xdr incidents classify 12345 --as true-positive --determination phishing --write
ldo-go xdr incidents close 12345 --as false-positive --determination not-malicious --comment "A known scanner" --write
ldo-go xdr incidents comment 12345 -m "Waiting on the device's owner" --write
ldo-go xdr incidents tag 12345 --add pci --remove triage --write
```

Each takes several incidents: as arguments, `-` for stdin, or `-f FILE` with `--column`,
`--sheet` and `--where`, so the ids of a list can be piped in:

```bash
ldo-go xdr incidents list --since 1d --source sentinel -o json | jq -r '.[].id' | ldo-go xdr incidents tag - --add reviewed
```

What they do, and what keeps them safe:

- Without `--write` a command reads each incident, prints what it would change (the value
  now and the value after), and exits 3 when there is something to change. With `--write`
  it makes the changes and exits 0.
- An incident that is already as asked is left alone and nothing is sent for it, so a
  command run twice changes nothing the second time. A comment saying exactly what one
  already on the incident says is not added again.
- Every incident is read before any is changed: one that cannot be found, or an id that is
  not a number, stops the run with nothing changed.
- One run changes 20 incidents at most. With more to change, `--write` changes none and
  says so: raise the limit with `--max-changes` once the list has been looked at.
- A change that fails stops the run. The table still says which incidents were changed,
  which failed and which were not attempted, and the exit code is 1.
- An incident that was merged into another (its status is `redirected`) is left alone, named
  in a warning, and the exit code is 3.

A classification and its determination go together, as the portal offers them, so `classify`
and `close` take both:

| `--as` | `--determination` |
| --- | --- |
| `true-positive` | `multi-staged-attack`, `malicious-user-activity`, `compromised-account`, `malware`, `phishing`, `unwanted-software`, `other` |
| `informational` (expected activity) | `security-testing`, `line-of-business-application`, `confirmed-activity`, `other` |
| `false-positive` | `not-malicious`, `not-enough-data-to-validate`, `other` |
| `not-set` (`classify` only) | none: it takes the classification away |

`close` sets the status to resolved with what the incident was, and `--comment` is the reason
the portal shows beside the resolution. `status` gives `active` or `in-progress`; an incident
is resolved with `close`, so that it always says what it was. `tag` changes the tags people
give, not Defender's own, and matches a tag as it is written. Graph takes an incident's tags
as a whole list, so a tag someone else adds between a command reading them and writing them
is lost. A comment cannot be taken back.

Changing incidents needs `SecurityIncident.ReadWrite.All` on the Graph token, which the Azure
CLI's token never carries, and a role that may manage incidents, such as Security Operator:
use an `interactive` or `device-code` profile with
[your own app registration](authentication.md#your-own-app-registration).

A comment is sent once: if the request times out or the service answers with an error, it is
not sent again, since it may have been added. Run the command again and it adds the comment
only if it is not there by then.

The Python `ldo` does the same, and LibreDevOpsHelpers' `Set-LdoDefenderIncident` does it
from PowerShell, a dry run unless given `-Write`. The three plan the same changes, and are
held to the same cases (`internal/fakes/sharedcases/incident-changes.json`).

## Custom detection rules

```bash
ldo-go xdr detections list                          # every rule: status, schedule, severity, tactic
ldo-go xdr detections list --status autoDisabled    # the ones Defender turned off itself
ldo-go xdr detections show "Certutil used to download remote content"
ldo-go xdr detections show 7506 --yaml > certutil.yaml
ldo-go xdr detections export ./custom-detections   # every rule, as YAML files for Terraform
ldo-go xdr detections export ./backup --no-id      # a backup that creates the rules anew
```

With Sentinel run from the Defender portal, detections live there as custom detection rules:
an Advanced Hunting query on a schedule, and the alert (and any automated response) it
raises. The old Sentinel REST API's analytics rules belong to the Azure portal it is leaving,
so `ldo-go` reads these through Microsoft Graph (`security/rules/detectionRules`), in beta: `v1.0`
leaves a rule's look-back and how it groups events and alerts out of its answers.

**What not to rely on.** Microsoft announced for 1 October 2026 the removal of the legacy properties
(`isEnabled`, `detectorId`, `lastRunDetails` and others), and with `lastRunDetails` goes the
only report of how each run went. `ldo-go` uses none of them. The sign left is a rule's
`status`: `autoDisabled` means Defender turned the rule off itself, usually after its query
failed again and again. `list` exits 3 when it finds one.

**Export to YAML.** `export` (and `show --yaml` for one rule) writes the analyst layout of
[terraform-msgraph-xdr-custom-detection-rules](https://github.com/libre-devops/terraform-msgraph-xdr-custom-detection-rules):
one file per rule at `TACTIC/RULE-NAME.yaml`, the tactic being the rule's first, in kebab
case (`command-and-control/`), or `uncategorised/`. It is the conversion LibreDevOpsHelpers'
`Export-LdoCustomDetectionRule` does, and every file is checked in the tests against the
module's own schema:

- The rule's server id is kept, since the module keys rules by it, so `terraform import`
  lines up. `--no-id` leaves it out, for a backup meant to create the rules anew.
- A rule Defender turned off is written `disabled`, since the schema allows only enabled and
  disabled, with a `TODO(export)` comment saying why and to fix its query first.
- A rule written the old way (a schedule period, a category and technique list, impacted
  assets, response actions) is converted where it can be; what cannot be is a `TODO(export)`
  comment, never dropped. So is a rule that maps no entities, which the schema requires.
- A look-back, or a way of grouping events, alerts or incidents, is written where it is not what
  Defender does by itself, since the module sets back what a file does not give.
- A rule carrying automated actions is noted, since the module call then needs
  `allow_automated_actions = true`.
- Files already there are kept unless `--force`, and two rules whose names make the same file
  name both survive (the second gets its id added). Nothing is written through a link or
  outside the folder named, and the tenant is only read.

Rules need `CustomDetection.Read.All` on the Graph token. The Azure CLI cannot ask for it, so
use a profile with [your own app registration](authentication.md#your-own-app-registration),
or have an admin consent the delegated permission for the Azure CLI's own app
(`04b07795-8ddb-461a-bbee-02f9e1bf7b46`).

## Checking continuous rules offline

```bash
ldo-go xdr detections check                         # every rule in rules/
ldo-go xdr detections check rules/email -o json
```

A rule whose `frequency` is `PT0S` runs continuously: Defender checks each event as it arrives,
in near real time, rather than querying on a schedule. It runs one only when the query works on
one event at a time, within the limits Microsoft lists in
[Create and manage custom detection rules](https://learn.microsoft.com/defender-xdr/custom-detection-rules):

- one table from its list, read first, as the Terraform module also requires, so no `let`
  before it (`IdentityInfo` is not on the list);
- only the operators `where`, `extend`, `project`, `parse`, `parse-kv`, `project-away` and
  `project-rename`, and the functions
  [Azure Monitor's transformations](https://learn.microsoft.com/azure/azure-monitor/essentials/data-collection-transformations-structure)
  allow: no `summarize`, `join`, `union` or `mv-expand`, and no `has_any`, `has_all`, `in~`
  or `between`, for each of which the message says what to write instead;
- no comments;
- a regular expression written in the query as a quoted string, each backslash doubled
  (`"\\d"` for `\d`), not verbatim (`@"\d"`);
- not `EmailEvents`' `LatestDeliveryLocation` or `LatestDeliveryAction`.

`check` names each problem at its line and column in the rule's file, in the same table as
`ldo-go yaml check`'s, and exits 3 when there is one:

```text
FILE                                   LINE  COLUMN  SEVERITY  RULE                 MESSAGE
-------------------------------------  ----  ------  --------  -------------------  -------------------------------------------------------------------------------------------------------------------
rules/endpoint/event-log-cleared.yaml  14    62      error     continuous-operator  has_any is not one of the operators a continuous rule may use: write has ... or has ... instead
rules/endpoint/event-log-cleared.yaml  15    20      error     continuous-operator  in~ is not one of the operators a continuous rule may use: write =~ ... or =~ ..., or tolower(...) in (...) instead
rules/endpoint/event-log-cleared.yaml  16    34      error     continuous-operator  has_any is not one of the operators a continuous rule may use: write has ... or has ... instead
1 rule file(s), 1 continuous: 3 error(s), 0 warning(s)
```

A rule on a schedule may use all of KQL, and is not checked. Nothing signs in and the emulator
is not needed: the query is read by ldo-go itself. Where Microsoft's pages disagree (the custom
detections page shows a `summarize` as fit to run continuously, which the list it links to
rules out), `check` follows the list. LibreDevOpsHelpers' `Test-LdoDetectionRule` checks the
same, reading the query with Kusto.Language, and the two agree case for case.

### Action types Defender writes

```bash
curl -fsSo action-types.json https://xdrinternals.com/ActionTypeSchema-latest.json
ldo-go xdr detections check rules hunts --action-types action-types.json
ldo-go xdr detections check --action-types action-types.json --action-types ours.yaml
```

A rule that compares `ActionType` with a value Defender never writes can never fire, and its
tests pass all the same, since the rows they hold were written by the same hand as the query:
`"SID History changed"` matches nothing, where Defender writes `"SID-History changed"`. With
`--action-types`, `check` reads each value a query compares (`==`, `!=`, `=~`, `!~`, `in`,
`in~`, `!in`, `!in~`, and `startswith`, `endswith`, `contains` and `has` with their `!` and
`_cs` forms) against the list for the tables it reads, whatever its frequency:

```text
FILE                                       LINE  COLUMN  SEVERITY  RULE         MESSAGE
-----------------------------------------  ----  ------  --------  -----------  ------------------------------------------------------------------------------------------------------------------------------
rules/identity/sid-history-changed.yaml    15    25      error     action-type  "SID History changed" is not an action type of IdentityDirectoryEvents, as Defender's schema lists them: did you mean "SID-History changed"?
hunts/network/beaconing.yaml               9     25      error     action-type  Defender writes "ConnectionSuccess": write it so, or compare with =~
```

Microsoft lists each table's action types only in the portal's schema reference.
[XDRInternals](https://xdrinternals.com) publishes them as JSON, a list of `TableName` and
`ActionTypes`, and any file of that shape, JSON or YAML, adds to it: repeat `--action-types`
for a list of your own, of values Defender writes that the published one lacks. A query that
reads a table with an `ActionType` column that no list covers, such as `CloudAppEvents`, whose
action types are Office 365's audit operations, is not checked for them, since a value could be
that table's. Values in a `let`, or built in the query, are not read. Hunt files can be checked
too: this is all that applies to them.

## Testing custom detections offline

```bash
docker run -d -e ACCEPT_EULA=Y -p 8080:8080 mcr.microsoft.com/azuredataexplorer/kustainer-linux:latest
ldo-go xdr detections test                          # every rule in rules/, with its tests in tests/
ldo-go xdr detections test rules/endpoint --case "Word launches encoded PowerShell"
ldo-go xdr detections test --tables tables.json -o json
```

`test` runs custom detection rules, in the layout of
[terraform-msgraph-xdr-custom-detection-rules](https://github.com/libre-devops/terraform-msgraph-xdr-custom-detection-rules),
against rows a test file gives, in Microsoft's
[Kusto emulator](https://learn.microsoft.com/en-us/azure/data-explorer/kusto-emulator-overview):
the Kusto engine in a container on your own machine. No tenant is needed, so a rule can be
proved to fire, and to stay quiet, before it is deployed, in CI as well as at your desk.
Starting the emulator accepts Microsoft's licence for it (`ACCEPT_EULA=Y`); Podman works as
Docker does.

**Test files.** Each rule's tests are a YAML file of the same name anywhere under `tests/`
(`--tests` names another folder): Terraform names a rule by its file name, so the names are
unique. A file holds cases, each with the rows, by table, that the rule runs on:

```yaml
cases:
  - name: Word launches encoded PowerShell
    description: The phishing pattern the rule is for.
    expect: alert                 # or no_alert
    count: 1                      # optional: exactly this many rows
    rows:
      DeviceProcessEvents:
        - Timestamp: -10m         # ten minutes before the run; or now, or 2026-12-01T10:00:00Z
          ReportId: 101
          DeviceId: device-1
          DeviceName: finance-pc-07
          InitiatingProcessFileName: WINWORD.EXE
          FileName: powershell.exe
          ProcessCommandLine: powershell.exe -NoP -enc SQBFAFgA
  - name: An admin runs encoded PowerShell from a terminal
    expect: no_alert
    rows:
      DeviceProcessEvents:
        - Timestamp: -5m
          InitiatingProcessFileName: WindowsTerminal.exe
          FileName: pwsh.exe
          ProcessCommandLine: pwsh -enc SQBFAFgA
```

A column a row leaves out is empty. Write a good case and a lookalike that must not alert
for every rule: the lookalike is what keeps a rule quiet in a real estate.

**What passes.** Each case runs alone in a scratch database, which is dropped at the end: its
rows are loaded, the rule's query runs, and the case passes when it alerts (or not) as
expected and its result has the columns Defender needs to raise the alert and every column
the rule maps. Defender needs `Timestamp` always, with `DeviceId` and `ReportId` for a
Device table, nothing more for an Alert table, and `ReportId` for any other. A rule with no
tests fails, and so does anything wrong in a test file, each problem with its line and
column: a table or column that does not exist (with the name you probably meant), a value
of the wrong type (a quoted number, a time that is not one), a key a case does not have.

**A query the engine refuses.** Each rule's query runs once on empty tables before its cases.
If the engine refuses it, that is one failure for the rule, at the line and column in the rule's
file, and its cases do not run, since they would all fail alike:

```text
rules/endpoint/event-log-cleared.yaml:14:5: the query failed: SYN0002: Query operator expected.
rules/endpoint/shadow-copies-deleted.yaml:14:43: the query failed: SEM0100: 'where' operator: Failed to resolve table or column or scalar or graph expression named 'ProcessCommandLin'; did you mean ProcessCommandLine?
```

The engine places a syntax error by its line in the query, which a `query: |` block keeps as
lines of the file; a query written another way (`>`, or quoted) is placed at its start, with
the place in the query said beside it. A name the engine cannot resolve is placed where the
query first writes it, with the table or column you probably meant.

**Tables.** The emulator holds Defender's tables as Microsoft's
[advanced hunting reference](https://learn.microsoft.com/en-us/defender-xdr/advanced-hunting-schema-tables)
lists them: all 66, each with the columns and types its page gives
([Files from Microsoft](development.md#files-from-microsoft)). That is Defender's own copy
of a table, which is not the copy a Sentinel workspace keeps: a workspace adds columns
(`MachineGroup`, and `TimeGenerated`, `TenantId` and the like), and holds as `dynamic` some
JSON that Defender holds as text, the `AdditionalFields` of the Device tables among it. A
rule reads such a column with `parse_json`, and a test gives it as the text Defender holds:

```yaml
rows:
  DeviceEvents:
    - Timestamp: -5m
      ActionType: UserAccountAddedToLocalGroup
      AdditionalFields: '{"GroupName": "Administrators", "GroupSid": "S-1-5-32-544"}'
```

Where Microsoft's two references spell a column differently (`Isp` and `ISP` in
`CloudAppEvents`, for one), the table has both spellings: Kusto tells them apart, and only a
tenant can say which Defender has. A table it does not have, one of your own, or one you
know better than the reference does (a file's table takes the place of the one shipped under
its name) goes in a file given with `--tables`:

```json
{"tables": {"MyTable": {"Timestamp": "datetime", "ReportId": "long", "Detail": "string"}}}
```

or as a list of columns for each table:

```json
{"MyTable": [{"name": "Timestamp", "type": "datetime"}, {"name": "Detail", "type": "string"}]}
```

`--engine` (or `LDO_KUSTO_ENGINE`) gives the emulator's address, `http://localhost:8080` by
default; it must be on this machine, since the tests make and drop a database there.
`test` exits 3 when a case fails, and 1 when the emulator cannot be reached.

## Exclusions

```bash
ldo-go xdr detections check rules --exclusions exclusions
ldo-go xdr detections test --exclusions exclusions
```

A rule that alerts on a service account doing its job is usually tuned by editing its query,
and why, who asked and when to look again are lost in the diff. An exclusion keeps them beside
the values it leaves out, in a file of its own:

```yaml
exclusions:
  - kind: accounts                          # one of the rule's entity mapping groups
    values: [svc-backup@contoso.com]
    rules: [privileged-group-member-added]  # by id or file name, or ["*"] for every rule
    reason: The backup service adds itself to Backup Operators each night.
    expires: "2027-03-31"                   # the last day it applies (UTC), quoted
    ticket: CHG0012345                      # optional
    columns: [TargetAccountUpn]             # optional: only these of its mapped columns
```

Each value is compared, in any case, with every column the rule maps for that kind (`upn_column`,
`name_column`, `sid_column` and the rest, for `accounts`), or only with the columns that
`columns` names. Narrow an account to the column that means what you want to leave out: a
service account that adds members is the account making the change, not the one changed, and
leaving out the account changed would hide an attacker adding that account to a group. The
exclusions that apply to a rule become one `where` on the end of its query, which a continuous
rule may use too. A value is text: quote a number, and `yes`, `no`, `on` or `off`, which
Terraform reads as true or false:

```text
| where tolower(tostring(TargetAccountUpn)) !in (@"svc-backup@contoso.com")
```

[terraform-msgraph-xdr-custom-detection-rules](https://github.com/libre-devops/terraform-msgraph-xdr-custom-detection-rules)
appends the same line at deploy, from the same files, from version 4.1.0. Its tests and ldo-go's
meet the same cases, so what you test is what is deployed.

`test --exclusions` runs each rule as it is deployed, with the exclusions in force applied,
so a test case shows whether an exclusion hides an alert it should not. `check --exclusions`
checks each file as it is written, and each exclusion against the rules: one past its date is
an error, since it is no longer applied, and one within 30 days of it a warning, so it is
renewed or let lapse on purpose. So is naming a rule there is not (with the name you probably
meant), or one that maps nothing of the exclusion's kind, or a column no rule it applies to
maps. Check the whole rules folder, so that every rule an exclusion names is among those
checked. Write `"*"` quoted: unquoted, YAML reads it as an alias. Quote the date too, or
Terraform's `yamldecode` makes it a time (`2027-03-31T00:00:00Z`), which the module reads as its
day all the same, and `ldo-go yaml check` warns of it. An exclusion past its date stops applying at
the first deploy after it, so plan on a schedule.

## Testing hunting queries offline

```bash
ldo-go xdr hunts test                               # every hunt in hunts/, with its tests in tests/
ldo-go xdr hunts test hunts/endpoint --case "A parent seen on one device"
ldo-go yaml get hunts/endpoint/rare-parent-of-shell.yaml query | ldo-go xdr hunt   # run one in the tenant
```

A hunt is a hunting query kept as a YAML file, so a team can review, reuse and test it like a
rule. `hunts test` reads only its `query`; anything else in the file (the question it answers,
its ATT&CK techniques, what to do with its rows) is yours to keep, and to check with
`ldo-go yaml check --schema` against a schema of your own:

```yaml
title: Shells started by rare parents
query: |
  DeviceProcessEvents
  | where FileName in~ ("cmd.exe", "powershell.exe")
  | summarize Devices = dcount(DeviceId) by Parent = tolower(InitiatingProcessFileName)
  | where Devices <= 2
```

Its tests run in the Kusto emulator as a rule's do (see
[Testing custom detections offline](#testing-custom-detections-offline): the same test file
layout, rows, times and `--tables`), with two differences. A case expects `rows` or `no_rows`,
not an alert, and may name the `columns` its result must have. And a hunt may summarise, so
its result need not have the columns Defender needs to raise an alert:

```yaml
cases:
  - name: A parent seen on one device
    expect: rows                  # or no_rows
    count: 1                      # optional: exactly this many rows
    columns: [Parent, Devices]    # optional: the result has these
    rows:
      DeviceProcessEvents:
        - Timestamp: -1h
          DeviceId: device-1
          InitiatingProcessFileName: updater.exe
          FileName: cmd.exe
  - name: The same parent in any case is one parent
    expect: no_rows
    rows:
      DeviceProcessEvents:
        - {Timestamp: -1h, DeviceId: d1, InitiatingProcessFileName: excel.exe, FileName: cmd.exe}
        - {Timestamp: -1h, DeviceId: d2, InitiatingProcessFileName: excel.exe, FileName: cmd.exe}
        - {Timestamp: -1h, DeviceId: d3, InitiatingProcessFileName: EXCEL.EXE, FileName: cmd.exe}
```

The second case is the kind worth writing: without `tolower`, `summarize` counts `excel.exe`
and `EXCEL.EXE` as two parents, each rare, and the hunt reports both. Only the real engine
shows that, which is why hunts are tested in it. A hunt with no tests, anything wrong in a
test file and a query the engine refuses fail, each at its line and column, and `hunts test`
exits 3 when a case fails, and 1 when the emulator cannot be reached.

## MDE Client Analyzer results

Microsoft's [MDE Client Analyzer](https://learn.microsoft.com/defender-endpoint/overview-client-analyzer)
checks one device's Defender for Endpoint (connectivity, services, configuration, versions)
and zips what it finds with everything it collected. `xdr analyzer` reads those zips, one or
many, and lists each device's findings, errors first:

```bash
ldo-go xdr analyzer MDEClientAnalyzerResult.zip                 # one device's findings
ldo-go xdr analyzer results/*.zip --severity warning            # many: only warnings and errors
ldo-go xdr analyzer MDEClientAnalyzerResult.zip --guidance      # with what to do about each
ldo-go xdr analyzer MDEClientAnalyzerResult.zip --facts         # its OS, versions and services
ldo-go xdr analyzer results/*.zip -o json > analyzer.json       # every result in full
```

It takes the zip itself, the folder it unpacks to, or the results XML, from:

- **Windows**, `MDEClientAnalyzer.cmd`: it reads `SystemInfoLogs\MDEClientAnalyzer.xml`,
  whose findings carry their own severity, check, result and guidance.
- **Linux and macOS**, the support tool (`mde_support_tool.sh` or its compiled
  `MDESupportTool`): it reads `mde.xml`. Those findings are ids alone, so `ldo-go` says what
  each means, or uses the tool's own `events.xml` where the zip carries it.

Everything is read here: nothing is sent anywhere, and nothing in the zip is unpacked to
disk (only the results file is read, up to 16 MB). Exits 3 when a device has an error or a
warning.
