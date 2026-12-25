# Security Policy

## Supported Versions

Only the latest release, and `main`, receive security updates. `ldo-go` is an experimental
port: fixes land on `main` and go out in the next release.

## Scope

`ldo-go` is a command line tool that runs on your own machine or in your CI. It gets access
tokens from the Azure CLI, a person's own sign-in, an app registration or a managed identity,
and calls Microsoft Graph, Defender for Endpoint, Azure Resource Manager, Key Vault (metadata
only), Log Analytics, ServiceNow, Jira and Confluence. It reads, apart from the few commands
that change a tenant or a site, and those change nothing until they are given `--write`.
There is no server, no hosted service and no telemetry.

In scope:

- Token handling: any path by which an access token could be printed without `--raw`,
  written to disk, logged, or sent to a host other than the configured API.
- Credentials (`internal/microsoft/identity`): any way for a client secret or federated
  token to be logged, shown in an error, or sent anywhere but the Entra token endpoint.
- Kept sign-ins (`internal/core/tokenstore`): any way for the file to be created readable by
  other accounts or used while it is, for an access token (rather than a refresh token) to
  be kept, or for one profile's sign-in to be used for another cloud, app or tenant; and, for
  a `keychain` cache, any way for one to be written unencrypted, for its key to be anywhere but
  the operating system's keychain, or for a file that was changed to be used. The plain file
  being readable by the account that owns it, or by root, is the documented trade of the
  option, not a vulnerability.
- Saved secrets (`internal/core/keychain`): any way for a secret to be on a command line, in a
  log or an error, printed without `--raw`, or kept or given back other than exactly as it
  was given. A program running as you being able to read one is how these stores work, not a
  vulnerability.
- ServiceNow sign-in (`internal/servicenow`): any way for a password, client secret or
  token to be logged, printed without `--raw`, or sent to a host other than the profile's
  instance; for the browser sign-in to accept an address from another sign-in (its `state`
  and PKCE checks), or the `sdk` sign-in a code from one (its PKCE check); for a public
  client's or the `sdk` sign-in to send a client secret; and for a kept sign-in to be used
  for another instance, application or profile. The `snow` commands only read, apart from
  `snow sir raise` with `--write`, which makes one security incident and changes nothing
  else.
- The HTTP client (`internal/core/httpx`), including its host pinning for next links,
  redirect handling and TLS verification, and the network rules (`internal/core/network`):
  the proxy, `no_proxy`, the certificates, and the bundle written for the Azure CLI.
- Commands that write (`planner add-news` and `add-rollup`; `xdr incidents assign`,
  `status`, `classify`, `close`, `comment` and `tag`; `jira assign`, `transition`, `label`
  and `comment`; `pim activate` and `deactivate`; `copilot apps publish`; `snow sir raise`):
  any way for one to change anything without `--write`, or for an incident, Jira, PIM or
  Copilot command to change more in one run than `--max-changes` allows; any way for `copilot
  apps publish` to send a package that `copilot validate` fails; and any way for `snow sir
  raise` to make more than one security incident in a run, or a second while one with the
  same short description is open.
- PIM: any way for `pim activate` or `deactivate` to act for anyone but whoever is signed
  in, to send anything but the request that activates or deactivates a role they are
  eligible for, or to send it twice; and any way for any `pim` command to assign a role,
  change a role's settings or approve a request. The other `pim` commands are meant to read
  only.
- Graph and Logic Apps: any way for a command meant to read to make a request other than a
  GET (the query endpoints aside), or to create or change a workflow.
- How external tools are run (`internal/core/process`, `internal/microsoft/azcli`), including
  any way for input to reach a shell or change the arguments passed to a tool.
- Input files (`internal/core/inputs`, `internal/core/sheets`): any way for a text file, CSV
  or Excel workbook to run code, read files it should not, exhaust memory past the per-part
  size cap, or reach the XML parser with a document type declaration.
- Copilot packages (`internal/microsoft/copilot`): any way for a zip or a folder being
  checked to write a file, have one outside it read, or exhaust memory past the size limits.
- Files written (`terraform sort` and `docs`, `logicapp export`, `xdr detections export`):
  any way to write outside the folder named, or through a link.
- Terraform policies (`internal/terraform/policy`): any way for `terraform policy fmt` to
  change a file that is not a policy or a test, for the other `terraform policy` commands to
  change any, or for one of them to stop a program that was not started from its own copy of
  the policies.
- Filter and path construction, where a name could alter an OData filter, a KQL query, an
  ARM path, an encoded query or the host a request goes to.
- The workflows in `.github/workflows/`, including their permissions and the release job.

Out of scope:

- The token checks not verifying signatures. This is documented behaviour: they answer "is
  this the token I meant to get?", not "is this token genuine?".
- What your own account is allowed to read. The tool uses your permissions and cannot grant
  more.
- Vulnerabilities in the Azure CLI or the services themselves. Report those to their
  owners, for Microsoft through the
  [Microsoft Security Response Center](https://msrc.microsoft.com/report).
- Vulnerabilities in dependencies that already carry a public advisory: govulncheck and
  Dependabot track those.

## Reporting a Vulnerability

Report privately using GitHub's private vulnerability reporting:

**https://github.com/libre-devops/ldo-go-cli/security/advisories/new**

Do **not** open a public issue for an undisclosed vulnerability, and never include a real
access token, tenant id or host name in a report. Use placeholders.

Please include the affected component and version or commit, reproduction steps, the impact
you believe it has, and any suggested remediation.

## What to Expect

- Acknowledgement of receipt within **3 business days**.
- An initial triage decision within **7 business days**.

If the report is accepted, we will develop a fix and coordinate disclosure timing with you
once a patch is released. If it is declined, we will tell you why. This is a
volunteer-maintained experiment, so please be reasonable about timelines.
