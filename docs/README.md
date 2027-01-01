# Documentation

[Back to the README](../README.md)

## Using it

| Page | What it covers |
| --- | --- |
| [Configuration](configuration.md) | the config file, profiles, options every command takes, HTML reports, JSON and logs, environment variables, exit codes |
| [Signing in](authentication.md) | the ways to sign in, automation, when a sign-in lapses, keeping a sign-in, your own app registration |
| [Permissions](permissions.md) | what each command needs, and what the Azure CLI's token covers |
| [Proxies and certificates](network.md) | corporate proxies, cntlm and Px, TLS inspection, `network test` |
| [How it differs from the Python ldo](differences.md) | every way `ldo-go` and the Python `ldo` differ, and why |

## Commands

| Page | Commands |
| --- | --- |
| [Devices](devices.md) | `devices check`, `watch`, `show`, `av-signature` |
| [Entra ID and Intune](entra.md) | `entra ...`, `intune devices`, tokens |
| [Defender XDR](defender.md) | `xdr ...`: machines, alerts, vulnerabilities, hunting, a device's timeline, pivoting on an indicator, incidents and changing them, detection rules, analyzer results |
| [Microsoft Graph](graph.md) | `graph ...` |
| [Azure, Key Vault and Log Analytics](azure.md) | `azure ...`, `keyvault expiry`, `logs ...` |
| [Azure Policy](azure-policy.md) | `azure policy aliases`, `eval`, `test` |
| [Privileged Identity Management](pim.md) | `pim ...` |
| [Logic Apps](logic-apps.md) | `logicapp ...` |
| [ServiceNow](servicenow.md) | `snow ...` |
| [Security incident fields](servicenow-sir-fields.md) | every field of a ServiceNow security incident, and its choices |
| [Jira and Confluence](atlassian.md) | `jira ...`, `confluence ...` |
| [Copilot agents](copilot.md) | `copilot validate`, `test`, `apps list`, `show`, `publish` |
| [Message Center and Planner](message-center.md) | `news ...`, `planner ...` |
| [Terraform modules and policies](terraform.md) | `terraform sort`, `terraform docs`, `terraform coverage`, `terraform policy ...` |
| [JSON and YAML](json-and-yaml.md) | `json show`, `get`, `check`, `merge`; `yaml show`, `get`, `check` |

## Working on it

| Page | What it covers |
| --- | --- |
| [Development](development.md) | building, the `just` recipes, the tests and their fakes, the self-test, CI and releasing |
| [Logic App validation notes](logic-app-validation-notes.md) | why each Logic App check exists, the engine behaviour they and `logicapp eval` rest on, and the checks to come |
| [Policy evaluation notes](policy-evaluation-notes.md) | how `azure policy eval` reads what Microsoft Learn leaves unsaid |
| [AI.md](../AI.md) | the conventions, for people and for AI coding assistants alike |
| [Contributing](../CONTRIBUTING.md) | how to propose a change |
| [Security](../SECURITY.md) | reporting a vulnerability, and what the tool does and does not do with your data |
