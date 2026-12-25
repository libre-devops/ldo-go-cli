# ServiceNow

[Back to the docs](README.md)

```bash
ldo-go snow sign-in                  # sign in once; the sign-in is kept
ldo-go snow whoami                   # who you are, your roles, which features they cover
ldo-go snow instance                 # the release, and whether Security Incident Response is there
ldo-go snow apps security --all      # applications (store and custom), active or not
ldo-go snow token --raw              # an access token, for curl or a script
ldo-go snow sign-out                 # forget the kept sign-in
ldo-go snow sir list                 # open security incidents, newest first
ldo-go snow sir fields               # every field a security incident has, and what it takes
ldo-go snow sir raise "Phishing email" -s severity=High    # what it would raise; --write raises it
```

## Signing in

Sign-in is OAuth, through an application registry entry on the instance, or with
`sign_in = "sdk"` through the ServiceNow SDK application the instance comes with. You sign in
once and the refresh token is kept (as for Microsoft; see
[Keeping a sign-in](authentication.md#keeping-a-sign-in)), so later commands sign in by
themselves until it lapses, 100 days by default.

| `sign_in` | How |
| --- | --- |
| `browser` (the default) | `ldo-go` shows a link. Open it in any browser, sign in as usual (single sign-on and MFA work), then paste back the `http://localhost:8765/callback?code=...` address the browser lands on; the page not loading is expected. Works headless, and where passwords are not allowed on the API. The sign-in uses PKCE, so a code copied from the address alone is no use to anyone else. |
| `sdk` | the same in a browser, through the ServiceNow SDK application, so nobody has to make an entry: sign in, allow the ServiceNow SDK, and paste back the code the page shows (it is asked for hidden). See [Single sign-on with no entry of your own](#single-sign-on-with-no-entry-of-your-own). |
| `password` | your username and password, once, from `SNOW_INSTANCE_PASSWORD` or asked for (hidden). For a developer instance, or an account with a local password. |

The client secret comes from `SNOW_CLIENT_SECRET`, or `sign-in` asks for it (hidden) and keeps
it with the sign-in. A public client (`public_client = true`) and `sdk` have none. There is no
option to pass it on the command line, where it would land in your shell history.

`auth = "basic"` sends the password with every request instead. ServiceNow refuses that for
interactive accounts unless they hold the `snc_basic_auth_api_access` role, so prefer OAuth.

## Single sign-on with no entry of your own

Where people sign in to ServiceNow through the organisation's single sign-on (Entra ID, Okta),
an account usually has no ServiceNow password, so `password` and `auth = "basic"` cannot work.
A browser sign-in can: the instance sends the browser to the organisation's sign-in, MFA and
all, and once you are in, it gives `ldo-go` a token of its own. `ldo-go` never sees your password.

It needs an OAuth application on the instance to give the token to. `sign_in = "sdk"` uses the
ServiceNow SDK application, which instances come with for the platform's own developer tools,
so nobody has to make an entry:

```toml
[servicenow.profiles.work]
instance = "https://itsm.corp.example"
sign_in = "sdk"
```

```bash
ldo-go snow sign-in -p work
```

Open the link, sign in, choose **Allow**, and paste the code the page shows. The code is
single use, lasts minutes, and is no good without the proof `ldo-go` kept back (PKCE). The refresh
token is kept as for any profile, so you do this again only when it lapses.

- The page that shows the code needs the `sdk_support_admin` role. Admins have it; anyone else
  needs it granted. Without it the page shows an error, not a code.
- The instance's OAuth records show these sign-ins as the ServiceNow SDK, so tell whoever runs
  the instance that you use it.
- An instance can switch the application off. Sign-in then fails with `invalid_client`, and an
  entry of your own (below) is the way.

## Configuration

The environment is enough:

```bash
export SNOW_INSTANCE_URL=https://dev12345.service-now.com
export SNOW_CLIENT_ID=<client id>
ldo-go snow sign-in
```

or one profile per instance in the config file:

```toml
[servicenow]
default_profile = "work"

[servicenow.profiles.work]
instance = "https://itsm.corp.example"
client_id = "<client id>"

[servicenow.profiles.dev]
instance = "dev12345"          # short for https://dev12345.service-now.com
client_id = "<client id>"
sign_in = "password"
username = "admin"
```

| Key | Meaning |
| --- | --- |
| `instance` | Required. The instance's https address, or its name for `https://NAME.service-now.com`. |
| `auth` | `oauth` (the default) or `basic`. |
| `client_id` | The application registry entry's client id, else `SNOW_CLIENT_ID`. |
| `public_client` | `true` when the entry is a public client: no secret is asked for or sent. |
| `sign_in` | `browser` (the default), `sdk` or `password`, for `oauth`. `sdk` takes no `client_id`, `public_client`, `redirect_uri` or `client_secret_env`, and leaves `SNOW_CLIENT_ID` and `SNOW_CLIENT_SECRET` alone. |
| `username` | Needed for `sign_in = "password"` and `auth = "basic"`, else `SNOW_INSTANCE_USERNAME`. |
| `redirect_uri` | Where the browser is sent after a sign-in: `http://localhost:8765/callback` unless it says. It must match the entry's Redirect URL. |
| `token_cache` | Where the sign-in is kept: `file` (the default), `keychain` (encrypted) or `memory`. See [Keeping a sign-in](authentication.md#keeping-a-sign-in). |
| `password_env`, `client_secret_env` | Other variables to read the password and secret from, for a second instance. |
| `password_keychain`, `client_secret_keychain` | The names the password and secret are saved under in the operating system's keychain. See [Secrets in the keychain](authentication.md#secrets-in-the-keychain). |
| `password_command`, `client_secret_command` | The commands that print the password and secret, in place of those two. See [Secrets from a password manager](authentication.md#secrets-from-a-password-manager). |

`-p` picks a profile, or `LDO_SNOW_PROFILE`; without either, the section's `default_profile`,
then the one `SNOW_INSTANCE_URL` makes (called `env`), then the only one there is.

## The application registry entry

An admin on the instance makes it once, and everyone signs in through it:

1. All > System OAuth > Application Registry > New > **Create an OAuth API endpoint for
   external clients**.
2. **Name**: anything, e.g. `ldo`. Leave **Client Secret** empty to have one generated, then
   reopen the record to copy the Client ID and Secret.
3. **Redirect URL**: `http://localhost:8765/callback`, exactly (or a profile's
   `redirect_uri`).
4. **Refresh Token Lifespan**: how long a sign-in lasts; the default 100 days is fine.
   Leave **Access Token Lifespan** at its default.
5. **Active** ticked. Tick **Public Client** to have no secret at all, and set
   `public_client = true` on the profile: the PKCE proof then stands in for the secret.

A token can do what your account can, no more. The Python `ldo` and `ldo-go` can share one
entry; each keeps its own sign-in.

## Security Incident Response on a developer instance

A personal developer instance does not have it until you add it: on developer.servicenow.com,
open your instance's menu, choose **Activate Plugin**, and find Security Incident Response
(or, as admin on the instance, All > System Applications > All Available Applications). Then
`ldo-go snow instance` shows it installed.

## Security incidents

With Security Incident Response installed, `ldo-go snow sir` lists security incidents, shows
the fields one has, and raises one. The fields, the choices and the rules are the
instance's own, read from it each time: [Security incident fields](servicenow-sir-fields.md)
lists them as a developer instance has them, with what each is for.

```bash
ldo-go snow sir list --all --limit 20          # closed ones too
ldo-go snow sir list --mine -q "severity=1"    # yours, narrowed by an encoded query
ldo-go snow sir fields impact                  # fields whose name or label has "impact"
ldo-go snow sir fields --settable -o json      # every field raise can set, with its choices
ldo-go snow sir choices subcategory            # values and labels, by category
```

### Raising one

```bash
ldo-go snow sir raise "Phishing email reported by finance" \
  -d "Three people in finance clicked the link; passwords reset" \
  -s category=Phishing -s "subcategory=Spear phishing" \
  -s severity=High -s business_criticality=2 \
  -s "assignment_group=Security Incident Assignment" \
  -s "source_ip=203.0.113.10" -s "incident_detection_date=2026-12-20 09:30:00"
```

The short description is the first argument, the description `-d`, and any other field
`--set FIELD=VALUE` (`-s`), as `snow sir fields` names it:

- a choice by its value or its label (`category=Phishing`, `severity=1`, `severity=High` for
  `1 - High`). A subcategory's values repeat across categories, so it needs its category;
- a reference by its sys_id, or by the name it is shown by: a group's name, or a person's
  name, user ID or email. A name that finds nobody, or two, is refused;
- a list (`watch_list`, `information_impact`) with commas between;
- a date as `YYYY-MM-DD HH:MM:SS`, in UTC; `true` or `false`; a number; or text.

Everything is checked against the instance before anything is sent: a field it has not got,
a choice the field does not offer, a read-only field, and a person who is not in the
assignment group (which the instance's own business rule would refuse) stop the run. Without
`--write` it shows what it would raise and exits 3. With it, the security incident is made
once (after a timeout it is not sent again, in case it was made) and its number and link
are shown. When an open security incident has the same short description already, it is
left alone and named, so a second run raises nothing.

A business rule can still refuse what passes those checks. The error names the rule, as the
instance does: change what it objects to, or ask whoever looks after the instance.
Raising needs `sn_si.analyst` or above; `snow whoami` says whether your roles cover it.
