# Jira and Confluence

[Back to the docs](README.md)

`ldo-go jira` and `ldo-go confluence` read Atlassian Cloud as your own account, with an API token:
they see what you can in Jira and Confluence, and nothing more. Four `ldo-go jira` commands
change issues, and only when given `--write`: see [Changing issues](#changing-issues).

```bash
ldo-go jira whoami                                   # who the token reads as, and on which site
ldo-go jira issues --project OPS                     # a project's issues that are not done
ldo-go jira issues "assignee = currentUser() AND statusCategory != Done ORDER BY priority DESC"
ldo-go jira issue OPS-123                            # one issue, its description as Markdown
ldo-go jira issue OPS-123 --markdown > OPS-123.md    # the description alone
ldo-go jira projects                                 # the projects you can see
ldo-go jira assign OPS-123 --me                      # says what it would change, and changes nothing
ldo-go jira transition OPS-123 --to "In Progress" --write
ldo-go confluence spaces                             # the spaces you can see
ldo-go confluence pages --space OPS                  # a space's pages, newest change first
ldo-go confluence page 123456                        # one page, its body as Markdown
ldo-go confluence page 123456 --markdown > runbook.md
ldo-go confluence search 'type = page AND text ~ "restart"'
```

## Signing in

Make an API token at [id.atlassian.com](https://id.atlassian.com/manage-profile/security/api-tokens),
then either set three variables:

```bash
export JIRA_INSTANCE="https://contoso.atlassian.net"   # or just contoso
export JIRA_EMAIL="you@example.com"                    # the account the token belongs to
read -rsp "API token: " JIRA_TOKEN && export JIRA_TOKEN
```

or add profiles to the config file (`ldo-go config init` writes a template), one for each
site, and pick one with `-p` (or `LDO_ATLASSIAN_PROFILE`):

```toml
[atlassian]
default_profile = "work"

[atlassian.profiles.work]
site = "https://contoso.atlassian.net"
email = "you@example.com"
# token_env = "JIRA_TOKEN"   the variable holding its token, for a second site
# token_keychain = "jira"    or the name of a token kept in the keychain (ldo-go secret set jira)
# token_command = ["op", "read", "op://Work/Jira/token"]   or the command that prints it
```

`token_keychain` and `token_command` save exporting the token in every shell: see
[Secrets in the keychain](authentication.md#secrets-in-the-keychain) and
[Secrets from a password manager](authentication.md#secrets-from-a-password-manager).

The token is never in the file, never on the command line, and never printed: it goes with
the email as HTTP Basic, Atlassian Cloud's way for API tokens. Jira and Confluence share it.

## Jira

`issues` takes a JQL query, or `--project KEY` for that project's issues that are not done.
Jira refuses a query with no restriction at all, so without either it is every issue not
done, newest change first; `-n` sets how many (50 by default). Each row has the key, type,
status (green when done, amber in progress), priority, assignee, when it changed and the
summary. `issue` shows one issue's details, then its description as Markdown, and
`--markdown` prints the description alone.

### Changing issues

Four commands change issues. Each takes several (arguments, `-` for stdin, or `-f FILE`),
reads them, and says what it would change about each. Without `--write` nothing is changed,
and the command exits 3 when there is something to change:

```bash
ldo-go jira assign OPS-123 OPS-124 --to "ben brown"        # what it would change
ldo-go jira assign OPS-123 OPS-124 --to "ben brown" --write
ldo-go jira assign OPS-123 --me --write                    # or --nobody
ldo-go jira transition OPS-123 --to "In Progress" --write
ldo-go jira transition OPS-123 --to Done --via "Won't do" --write
ldo-go jira label OPS-123 --add reviewed --remove triage --write
ldo-go jira comment OPS-123 -m "Patched tonight" --write
ldo-go jira issues --project OPS -o json | jq -r '.[].key' | ldo-go jira label - --add reviewed
```

An issue that is already as asked is left alone, so a command run twice changes nothing the
second time. Every issue is read before any is changed, so one that cannot be found, or
cannot be changed as asked, stops the run with nothing changed. One run changes 20 issues at
most: with more to change, `--write` changes none until `--max-changes` is raised. If a
change fails, the rest are not attempted, and the table says how far the run got.

- `assign` looks for the person among those who can be given issues in each issue's
  project, by the start of their name or their email. More than one match is refused, with
  their names. An email its owner's privacy settings hide is not found by: use the name.
- `transition` moves an issue to a status by the transition its workflow has for it, which
  depends on the project and on where the issue stands. When none leads there, the run is
  refused and says where the issue can go; when several do, `--via` names the one to take.
  A transition whose screen will not go without a field (a resolution, say) is refused:
  make that move in Jira.
- `label` adds and removes labels, each on its own, so a label someone else adds meanwhile
  is kept. A label is one word, matched as it is written.
- `comment` adds plain text: each line is a paragraph, and no Markdown is read. An issue
  that has a comment saying exactly this already is left alone. A comment and a transition
  are sent once: after a timeout or an error from the service they are not sent again, in
  case they were taken. Run the command again and it makes the change only if it is not
  made by then.

There is no extra permission to ask for: an API token can already change whatever its
account can, so `--write` is the only thing between a command and the change. Each command
needs the project's own permission for it (Assign Issues, Transition Issues, Edit Issues,
Add Comments). Jira emails an issue's watchers about each change, and only an administrator
can turn that off, so these commands do not.

## Confluence

`pages` lists pages, the most recently changed first: every space's, or one's with
`--space` (a personal space's key is `~` and an id, as `spaces` shows it), or those with
one `--title`. `page` shows a page's details, then its body as Markdown: headings,
emphasis, links, lists, tables, quotes, code (Confluence's code macro among it) and tasks,
with macro settings left out. `search` takes CQL, Confluence's query language.
