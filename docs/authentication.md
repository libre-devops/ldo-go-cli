# Signing in

[Back to the docs](README.md)

`ldo-go` works as you: it signs in with your own account and can read only what you can.
Every sign-in goes through Microsoft's own Go libraries: azidentity, and MSAL for a person's
own sign-in.

## As yourself

| `auth` | When | Needs |
| --- | --- | --- |
| `azure-cli` (the default) | almost always: it reuses the sign-in you already have | `az login` |
| `device-code` | no Azure CLI at all, or over SSH, in WSL, in a container | a code to enter at the device login page |
| `interactive` | the same, in a browser on this machine | a browser |

```bash
ldo-go az use prod-tenant                 # switch the Azure CLI to a profile, signing in when needed
ldo-go az use prod-tenant --device-code
ldo-go az whoami                          # the Azure CLI's active account, and the profile it matches
ldo-go entra sign-out -p me               # forget a device-code or interactive profile's kept sign-in
```

Tokens are asked for per tenant, so `az use` is optional: a profile for another tenant works
without switching.

A `device-code` or `interactive` profile needs no Azure CLI: it signs in in pure Go, and
keeps the sign-in (see [Keeping a sign-in](#keeping-a-sign-in)). Without a `client_id` it
signs in as the Azure CLI's own public client, so its token carries the scopes the Azure
CLI's does. PIM on Entra roles and groups, incidents, Graph hunting, and Message Center and
Planner need scopes that token never has: for those, give the profile the `client_id` of
[your own app registration](#your-own-app-registration).

```toml
[microsoft.profiles.me]
tenant_id = "<tenant guid>"
auth = "device-code"            # or "interactive"
client_id = "<your app's id>"   # optional: without it, the Azure CLI's public client
```

## Automation

Unattended jobs can run the same commands with an identity of their own:

| `auth` | For | Needs |
| --- | --- | --- |
| `client-secret` | a job with an app registration and a secret | `client_id`, and the secret in `AZURE_CLIENT_SECRET` |
| `workload-identity` | CI and Kubernetes, with no secret at all | `client_id`, and a federated token from `AZURE_FEDERATED_TOKEN_FILE` or GitHub Actions OIDC |
| `managed-identity` | code on an Azure host | nothing, or `client_id` for a user-assigned identity |

These never lapse: every token is a fresh exchange. The secrets come from the environment,
under the names the Azure SDKs read, and are never taken on the command line or kept in the
config file. In GitHub Actions, give the job `id-token: write` and the app registration a
federated credential for the workflow, then fetch a released binary:

```yaml
permissions:
  id-token: write
  contents: read
steps:
  - run: |
      gh release download --repo libre-devops/ldo-go-cli --pattern ldo-go-linux-amd64 --output /usr/local/bin/ldo-go
      chmod +x /usr/local/bin/ldo-go
    env:
      GH_TOKEN: ${{ github.token }}
  - run: ldo-go --config .github/ldo.toml entra app-credentials -p ci --expiring 30d
```

## When a sign-in lapses

Access tokens last about an hour and are renewed for you, five minutes before they expire,
so a two-hour `devices watch` carries on by itself. A 401 drops the cached token and retries
once. Your sign-in behind them lasts days or weeks, but Entra ID ends it in cases no code can
avoid:

| Cause | Entra ID code | Again? |
| --- | --- | --- |
| a sign-in frequency policy (every 8 hours, say) | AADSTS70043, AADSTS70044 | yes, on that schedule |
| unused for too long (90 days) | AADSTS700082 | only after a long gap |
| a password change or expiry | AADSTS50132, AADSTS50133, AADSTS50055 | no |
| revoked by an administrator, or "sign out everywhere" | AADSTS50173 | no |
| MFA newly required, expired, or not set up | AADSTS50076, AADSTS50078, AADSTS50079 | depends on the policy |

For an `azure-cli` profile, the error names the cause and how to sign in again:
`ldo-go az use <profile>`, or `az login --tenant <tenant>`. Unlike the Python `ldo`,
`ldo-go` does not offer to sign the Azure CLI back in mid-command, so sign in and run the
command again. A `device-code` or `interactive` profile whose kept sign-in no longer works
signs in afresh: a new code to enter, or the browser.

After activating a role in PIM, the Azure CLI may hand out its old token (and old
permissions) for up to an hour; a `device-code` or `interactive` profile starts each command
with a new one.

## Keeping a sign-in

A `device-code` or `interactive` profile keeps its refresh token, so the next command signs
in without asking. Access tokens are never kept. `token_cache` on the profile says where:

| `token_cache` | Kept in | Use it on |
| --- | --- | --- |
| `file` (the default) | `~/.local/state/ldo/ldo-go-sign-ins.json` (`%LOCALAPPDATA%\ldo` on Windows, `~/Library/Application Support/ldo` on macOS), readable only by you | your own machines, headless or not |
| `keychain` | the same folder, in `ldo-go-sign-ins.json.sealed`, encrypted for your account on this machine | a desktop where you want it locked away |
| `memory` | nowhere: gone when the command ends | shared machines and jump hosts |

`LDO_TOKEN_CACHE` names another file, such as a container volume. An encrypted one has `.sealed` on
the end of its name.

A refresh token is as good as your sign-in to that app until it expires or is revoked. The
file is the trade the Azure CLI makes on Linux: fine on a machine that is yours. A file other
accounts can read is refused, as ssh refuses a readable key. Two commands running at once
take turns to change it, under a lock file beside it, so neither loses the other's sign-in.
It sits beside the Python `ldo`'s file, not in it, so each tool keeps its own sign-ins.

ServiceNow's kept sign-ins go in the same file: see [ServiceNow](servicenow.md#signing-in).

With `token_cache = "keychain"`:

- **The file is encrypted.** On Windows, Windows encrypts it for your account (DPAPI). On macOS and Linux
  it is AES-256-GCM, under a random key that `ldo-go` saves in your login keychain or keyring, as `key` of
  the service `ldo-go-sign-in`. A copy of the file, in a backup say, is no use without that key.
- **It is not a lock against your own account.** A program running as you can ask for the key as `ldo-go`
  does.
- **An earlier sign-in is moved.** The first command takes it out of the plain file, so you are not asked to
  sign in again.
- **It needs the keychain within reach.** Linux needs `secret-tool` and an unlocked keyring, as
  [below](#secrets-in-the-keychain). Over SSH a Mac's login keychain is locked until you run
  `security unlock-keychain`. While it is out of reach, `ldo-go` says why and signs you in for that command
  alone. What it could not read stays as it is.
- **A lost key costs one sign-in.** If the key is deleted, or the file is damaged, `ldo-go` says so and signs
  you in again.

## Secrets in the keychain

A password, an API token or a client secret can stay in the operating system's own store, so it is
neither in the config file nor exported in every shell:

```bash
ldo-go secret set snow-dev             # asks for it, without showing it
ldo-go secret list                     # what your profiles name, and whether each is saved
ldo-go secret get snow-dev             # is it saved? (--raw prints it, for piping)
ldo-go secret delete snow-dev
```

Then the profile gives the name, never the secret:

```toml
[servicenow.profiles.dev]
instance = "dev12345"
auth = "basic"
username = "admin"
password_keychain = "snow-dev"
```

| Setting | On | The variable that wins when it is set |
| --- | --- | --- |
| `password_keychain` | a ServiceNow profile | `SNOW_INSTANCE_PASSWORD`, or its `password_env` |
| `client_secret_keychain` | a ServiceNow profile | `SNOW_CLIENT_SECRET`, or its `client_secret_env` |
| `client_secret_keychain` | a Microsoft profile with `auth = "client-secret"` | `AZURE_CLIENT_SECRET` |
| `token_keychain` | an Atlassian profile | `JIRA_TOKEN`, or its `token_env` |

The variable winning means a pipeline needs no keychain, and nothing changes for one that sets it. It
wins for every profile that reads it: when you have two instances, leave it unset, or give each profile
a `password_env` of its own.

| On | It is kept in | Needs |
| --- | --- | --- |
| Windows | Credential Manager, as a generic credential called `ldo:snow-dev` | nothing |
| macOS 10.15 or later | your login keychain, as the account `snow-dev` of the service `ldo` | nothing |
| Linux | the Secret Service: GNOME Keyring, KWallet, or KeePassXC with its Secret Service integration on | `secret-tool` (`libsecret-tools` on Debian and Ubuntu, `libsecret` on Fedora and RHEL) and an unlocked keyring |

- On Windows, one added by hand works too: Credential Manager > Windows Credentials > **Add a generic
  credential**, with `ldo:snow-dev` as the address, or `cmdkey /generic:ldo:snow-dev /user:me /pass`.
- The Python `ldo` and the LibreDevOpsHelpers PowerShell module read the same entries.
- Only your own account can read it, but any program running as you can. It keeps a secret out of files,
  shell history and other people's reach. It does not protect it from malware on your machine.
- A secret comes back exactly as it was given. `ldo-go` reads it back when it saves one, and refuses one too
  long to keep: 1,280 characters on Windows, 1,900 bytes on macOS, 8,191 bytes on Linux.
- To save one from a script or another tool, pipe it in: `some-tool | ldo-go secret set snow-dev --stdin`.
  Windows PowerShell 5.1 changes letters such as `ä` into `?` when it pipes to a command. PowerShell 7
  does not.
- Containers and servers usually have no keyring running, so use the variable there. Nor has WSL, which
  can [use one that Windows keeps](#secrets-from-a-password-manager).

## Secrets from a password manager

A profile can give the command that prints a secret instead: a password manager's, a vault's, or a script
of your own. `ldo-go` runs it when it needs the secret, uses what it prints, and keeps that nowhere.

```toml
[servicenow.profiles.dev]
instance = "dev12345"
auth = "basic"
username = "admin"
password_command = ["op", "read", "op://Work/ServiceNow/password"]
```

The settings are `password_command`, `client_secret_command` and `token_command`. They go on the same
profiles as the keychain ones above, in place of them, and the same variables win over them.
`ldo-go secret list` shows the program that each would run, without running it. The Python `ldo` has them
too.

| The secret is in | The command |
| --- | --- |
| 1Password | `["op", "read", "op://Work/ServiceNow/password"]` |
| Bitwarden | `["bw", "get", "password", "ServiceNow dev"]`, in a shell where `BW_SESSION` is set, as `bw unlock` says how to |
| KeePassXC | `["keepassxc-cli", "show", "-s", "-a", "Password", "/home/you/work.kdbx", "ServiceNow"]`, which asks for the database's password each time |
| pass | `["pass", "show", "snow-dev"]`, or `["sh", "-c", "pass show snow-dev \| head -n 1"]` for an entry with more lines |
| PowerShell SecretManagement | `["pwsh", "-NoProfile", "-Command", "Get-Secret snow-dev -AsPlainText"]` |
| Azure Key Vault | `["az", "keyvault", "secret", "show", "--vault-name", "kv-soc", "--name", "snow-dev", "--query", "value", "-o", "tsv"]` |
| Windows, and you are in WSL | `["ldo-go.exe", "secret", "get", "snow-dev", "--raw"]`, with `ldo-go` installed on Windows too, and the secret saved there. Or 1Password's `op.exe`, in place of `op` |

- It is a list: the program, then each of its arguments. No shell reads it, so nothing in it is expanded.
  Write `~` and variables out in full.
- It must print the secret and nothing else, on one line. Anything else is an error, and so is a command
  that fails, so what a locked password manager says is never sent as a password.
- It can ask you for what it needs, and has two minutes.
- Only your own config file can give one, in its usual place, and not a file given with `--config` or
  `LDO_CONFIG`. On Linux and macOS no other account may be able to write to it. Whoever can change that
  file can run a program as you, so look after it as you would a script.
- The program is found on `PATH`, or by its full path, and never in the current folder.
- On Windows, `az` and other `.cmd` files cannot be given a word with `"`, `%`, `!` or `^` in it. They and
  PowerShell can print letters such as `£` in an older encoding, which is refused. For PowerShell, put
  `[Console]::OutputEncoding = [Text.Encoding]::UTF8;` before the command.

## Your own app registration

The Azure CLI's token carries the scopes Microsoft chose, and the PIM, incident, hunting,
Message Center and Planner scopes are not among them. For those, `ldo-go` signs in as an app
registration of your own, made once per tenant by someone who may grant admin consent. The
Terraform in the Python `ldo`'s
[deploy/app-registration](https://github.com/libre-devops/ldo-cli/blob/main/deploy/app-registration/README.md#making-it)
makes it, and the one app serves both tools: a public client with no secret, holding the delegated
permissions of the areas you choose. By default those only read. It prints the profile to put in the
config file.

To let `ldo-go pim`, `ldo-go xdr incidents`, `ldo-go planner` or `ldo-go copilot apps` change
something with `--write`, make the app with that area in `write_areas`, such as
`write_areas = ["defender", "pim"]`.
[Areas](https://github.com/libre-devops/ldo-cli/blob/main/deploy/app-registration/README.md#areas)
lists every one and its permissions.

Graph insists on a ReadWrite scope even to list PIM requests, so `ldo-go pim requests` and `approvals`
need `pim` in `write_areas` too. `ldo-go` uses it to read, and for the one request `ldo-go pim activate`
or `deactivate` sends when given `--write`.
