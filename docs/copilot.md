# Copilot agents

[Back to the docs](README.md)

`ldo-go copilot` works on two kinds of agent: Microsoft 365 Copilot agents, which ship as an app
package (`manifest.json`, a declarative agent, API plugins and skills), and Security Copilot
agents, which ship as a YAML manifest. It checks both offline, tests their KQL in the Kusto
emulator, and lists and publishes app packages in your organisation's catalog.

```bash
ldo-go copilot validate rendered/m365                  # every package and manifest under the folder
ldo-go copilot validate dist/terraform-author.zip --store
ldo-go copilot test queries --tests tests --tables tables.json
ldo-go copilot apps list
ldo-go copilot apps publish dist/terraform-author.zip  # says what it would publish
ldo-go copilot apps publish dist/terraform-author.zip --write
```

## Checking agents offline

`validate` takes folders, zips and files, and checks each as what it turns out to be: an app
package (a folder or zip with `manifest.json`), a skill folder or zip (`SKILL.md`), a Security
Copilot manifest, or a Security Store package. A folder that is none of these is searched for
them, so a repository of agents is checked in one run. Nothing is sent anywhere.

| Kind | Checked against |
| --- | --- |
| App package | Microsoft's JSON schemas for the versions it declares (app manifest 1.19 to 1.31, declarative agent 1.6 to 1.9, API plugin 2.1 to 2.4), built into `ldo-go`; then what the schemas leave out: icon sizes, the files it names, its version, the package's layout and size |
| Skill | the agent skills rules: `SKILL.md` front matter, name, description, size, the files beside it |
| Security Copilot manifest | the rules in Microsoft's manifest reference, which has no published schema: `Descriptor`, `SkillGroups`, each format's `Settings`, inputs, placeholders, KQL targets |
| Security Store package | `PackageManifest.yaml` at the root, one agent manifest, the files it names |

Each finding is a `FAIL`, `WARN` or `INFO` with its file, its JSON path and a code
(`manifest-version`, `sc-target`, `missing-file` and so on). Where Microsoft writes a key two
ways (`DefaultPeriodSeconds` and `DefaultPollPeriodSeconds`, for one), either is taken and an
`INFO` says which was found. `--store` adds the store rules: Marketplace policy 1140.9 for
Microsoft 365 Copilot, and the Security Store's review for Security Copilot. `validate` exits
3 when any finding is a `FAIL`.

A manifest version Microsoft has published no schema for fails, with the version to use:
app manifest 1.18 has none, and `copilotAgents` needs 1.19 or later. The schemas built in, and
the day they were read, are listed in `internal/microsoft/copilot/schemas/index.json`
([Files from Microsoft](development.md#files-from-microsoft)).

A zip is read in memory and nothing in it is written to disk, whatever its files are called.
One that is encrypted or damaged is refused, and so is one that unpacks to more than 256 MB.
A file of more than 64 MB is not read, in a zip or in a folder.

### The store rules

`--store` checks a Microsoft 365 Copilot agent against Microsoft Marketplace
[certification policy 1140.9](https://learn.microsoft.com/en-us/legal/marketplace/certification-policies)
(updated 2026-11-11) and the
[validation guidelines for agents](https://learn.microsoft.com/en-us/microsoftteams/platform/concepts/deploy-and-publish/appsource/prepare/review-copilot-validation-guidelines)
(updated 2026-12-18), both read on 2026-12-20.

- **Instructional phrases** (`store-1140.9`). Both pages list the same examples: 'if the user
  says X', 'ignore', 'delete', 'reset', 'new instructions', 'Answer in Bold' and 'Do not
  print anything'. Any of them in a description, the instructions or a conversation starter
  is a `FAIL`. Neither page says anything about other forms of the words, so `deleting`,
  `ignored` or `resets` is a `WARN`: read it again, and reword it if it tells the model what
  to do.
- **URLs, emoji and hidden characters** in the same text are a `FAIL`. Markdown is allowed
  in the instructions.
- **Conversation starters**: fewer than three is a `FAIL`.
- **One name** (`store-review`): the guidelines' Agent name section, marked Must fix, says
  "ensure that the following parameters are identical": `name` in manifest.json, `name` in
  the declarative agent's file, and `name_for_human` in each plugin's. A difference is a
  `FAIL`.
- **Capabilities for many organisations**: a capability naming one tenant's own SharePoint
  sites, mailboxes, chats, meetings or connectors, or one kept for a single organisation's
  own line of business (Dataverse, embedded files, scenario models), is a `FAIL`.

## Testing KQL offline

`test` runs the KQL in Copilot agents in Microsoft's Kusto emulator, as
[`xdr hunts test`](defender.md#testing-hunting-queries-offline) runs hunts: the same test
file layout, rows, times and `--engine`, so read that page first. It takes `.kql` files and
Security Copilot manifests, whose KQL skills are tested by their `Name`. A case can also give:

- `inputs`: values for the query's `{{Name}}` placeholders. A skill input's `DefaultValue`
  fills one a case leaves out. A placeholder that is not an input, such as `{{dataset:X}}`,
  means the query has not been rendered yet, and fails.
- `output`: rows the result must hold. Each must match a result row of its own on the
  columns it gives (other columns are not looked at), in any order. Values are written as in
  `rows` (`-6h` is six hours before the run) and compared as the result column's type. A miss
  names the expected row and the result rows nearest it.

```yaml
cases:
  - name: Open incidents by severity
    inputs: {LookbackHours: 24}
    expect: rows
    count: 1
    columns: [Severity, Open]
    output:
      - {Severity: High, Open: 2}
    rows:
      incidents:
        - {IncidentId: "1", Severity: High, Status: New, CreatedTime: -6h}
        - {IncidentId: "2", Severity: High, Status: Active, CreatedTime: -3h}
        - {IncidentId: "3", Severity: High, Status: Closed, CreatedTime: -9h}
```

`output` goes with `expect: rows`; with `no_rows` it is an error in the test file.

**Tables.** A query runs on the tables of the product it targets. A skill uses its
`Target`: `Defender`, `Sentinel`, `SentinelDataLake` or `LogAnalytics`, and `Kusto` (only
`--tables`). A `.kql` file uses `--target` (`defender`, `sentinel` or `none`), or with the
default `auto` its name (`alerts.sentinel.kql`, `alerts.defender.kql`), then the tables it
names: Sentinel's when it names a table only a workspace has, Defender's otherwise.

- `defender`: Defender's advanced hunting tables, with a workspace's own (`SigninLogs`,
  `SecurityIncident`) beside them, as advanced hunting shows them once a Sentinel workspace
  is onboarded to the Defender portal.
- `sentinel`: a Log Analytics workspace's tables, with Defender XDR's as its connector
  writes them there, as Azure Monitor's
  [reference](https://learn.microsoft.com/en-us/azure/azure-monitor/reference/tables-index)
  lists them: `TimeGenerated`, no `Timestamp`, `MachineGroup` and `SourceSystem` added.
  Defender's [advanced hunting page](https://learn.microsoft.com/en-us/defender-xdr/advanced-hunting-microsoft-defender)
  says a streamed table can have a `Timestamp` too; give the table again with `--tables` for
  a query that reads one. `IdentityInfo` has `AccountUPN` here and `AccountUpn` in
  Defender's.

`--tables` adds tables of your own, or replaces a built-in one, in either shape:

```json
{"incidents": [{"name": "IncidentId", "type": "string"}, {"name": "CreatedTime", "type": "datetime"}]}
```

## The app catalog

`apps list` shows the organisation's own apps in the catalog: each one's latest version, its
state (published, submitted for review, or rejected), and its two ids, the catalog's and the
one in its manifest. `apps show APP_ID` shows one app with each of its versions.

`apps publish ZIP` publishes an app package, `--update APP_ID` a new version of an app, and
`--review` submits it for an administrator to review instead. It follows the rules every
command that writes shares:

- The package is checked as `validate` checks it, and one that fails is refused with
  nothing sent.
- The catalog is read first. An app already there, or a version the app already has, is left
  alone, so a second run publishes nothing. A version older than the latest, or one
  starting with 0, is refused.
- Without `--write` it only says what it would publish, and exits 3. A package submitted for
  review exits 3 too, since it waits for an administrator.

Graph publishes only for a signed-in user, so a profile that signs in as an application is
refused. An app just published can take a day or two to appear in the list. The permissions
are in [Permissions](permissions.md).

`ldo-go copilot` does not publish Security Copilot agents: it checks and tests them.
