# How it differs from the Python ldo

[Back to the docs](README.md)

`ldo-go` was checked against the Python `ldo` side by side: the same commands against the same
tenant, instance and files, and the same fixtures in the tests. Tables, CSV, KQL, YAML, what
the `json` and `yaml` commands show, find and report, Terraform files and READMEs, what the
`terraform policy` commands find, say and write, rewritten Logic App definitions, a Logic App
run offline, the offline tests of detections and hunts (against the same Kusto emulator), what
`copilot validate` finds in an agent, what `copilot test` sends a Kusto engine and makes of
its answers, Azure Policy definitions evaluated and tested offline and Message Center tasks
come out byte for byte the same; JSON records hold the same keys and values; and `self-test`
gives every command the same result in both. The code that reads JSON, YAML and Terraform
policies, checks JSON and YAML against a schema, evaluates Logic App expressions and checks
KQL was also run against the Python's on hundreds of thousands of generated inputs each, and
the cases both tools share (`internal/fakes/sharedcases`) pass in both. What differs is below.

## Signing in

- **Pure Go.** Every sign-in is Microsoft's own Go libraries: azidentity for the Azure CLI,
  client secrets, workload identity and managed identity, and MSAL for a person's device code
  or browser sign-in. A `device-code` or `interactive` profile needs no Azure CLI at all.
- **No app of your own needed.** Without a `client_id`, a `device-code` or `interactive`
  profile signs in as the Azure CLI's public client, with the Azure CLI's scopes. The Python
  `ldo` needs a `client_id` for either.
- **No offer to sign in again mid-command.** When a sign-in lapses, the error names the cause
  and what to run; the Python `ldo` offers, on a terminal, to sign the Azure CLI back in and
  carry on (`LDO_REAUTH`). `ldo-go` has no such prompt.
- **An encrypted file, not a keychain entry.** With `token_cache = "keychain"`, `ldo-go` keeps every
  sign-in in one encrypted file, and only the file's key in the macOS keychain or the Linux keyring.
  The Python `ldo` keeps each sign-in there whole. Windows encrypts a file for both. On Linux `ldo-go`
  needs `secret-tool`, where the Python `ldo` needs its `keychain` extra. Secrets saved with
  `ldo-go secret set` are the same entries in both.
- **Its own sign-ins.** They are kept in `ldo-go-sign-ins.json`, beside the Python `ldo`'s
  file rather than in it, so neither tool reads the other's refresh tokens.
- **A config file that a group can write to** may name a command for a secret only when that group is
  yours alone, which `ldo-go` reads in `/etc/group` itself. The Python asks the system, which also knows
  the groups that a directory such as LDAP keeps.

## JSON output

- **Key order.** A record's keys come out sorted, where the Python `ldo` keeps the order the
  service sent, or its own. The keys, their types and their values are the same, and
  `internal/cli/testdata/json-output.json` records every command's shape as the Python's
  `json_output.json` does. Where a file is written back (a Logic App export), the order is
  kept.
- **Times.** A timestamp ends in `Z` (`2026-09-24T12:00:00Z`), where Python's `isoformat()`
  writes `+00:00`. Both are RFC 3339 in UTC. It is written to the second, so a fraction of
  a second the service sent is dropped, where the Python keeps it
  (`2026-09-24T12:00:00.123456+00:00`): `xdr pivot`'s `first_seen` and `last_seen` show it.
- **Characters outside ASCII** are written as they are (`Zürich`), where the Python `ldo`
  writes them as `\u00fc` escapes when its output is piped. Both are the same JSON.
- **A file name that is not UTF-8** has U+FFFD for each byte that is not, where the Python
  writes half a surrogate pair (`\udce9`). It writes that in a message on stderr too, where
  `ldo-go` writes the byte as it is.

## Reading JSON and YAML

- **Where the Python stops with a traceback, `ldo-go` answers.** A few inputs make the
  Python `ldo` fail with an error of Python's own rather than a message: `NaN` or `Infinity`
  run into a longer word (`NaNx`) under `json check` or `--repair`, a whole number of more
  than 4,300 digits, a path whose item number is that long, a merge or patch of a document
  nested about 1,000 deep, hundreds of `? ` in a row inside YAML's `[ ]`, and input that is
  not UTF-8 on stdin. `ldo-go` reads what can be read (the long number, the deep document)
  and gives an error with its place for the rest.
- **Half a surrogate pair.** `"\ud800"` alone is not a character. Python keeps it and Go's
  text cannot, so it is read as U+FFFD, as Go's own JSON reader reads it, and two keys that
  differ only in such halves are one key.
- **Newer Unicode.** Go 1.27 knows Unicode 17 and Python 3.13 knows 15.1. A value quoted in
  a message has the characters that do not print written as escapes, and the 9,988
  characters added since print in Go and are escaped by that Python. Keys that "differ only
  in case" are compared with Python 3.13's own table, so those agree.
- **A JSON Schema `pattern` Go's regular expressions cannot do** is refused, with the words
  a pattern that cannot be read gets ("cannot be read as a regular expression here"): a
  backreference (`\1`, `(?P=name)`) or a conditional, a possessive repeat (`a*+`) or an
  atomic group (`(?>`), `\N{NAME}`, repeats that multiply out past 1,000,000, and groups
  more than 300 deep. The Python reads these. Every other pattern matches as it does in the
  Python, which is as ECMA 262 reads it (`\d` is 0 to 9, `$` is the end of the text). A
  count in the tens of thousands that is not tied to the start of the text
  (`[\s\S]{0,65535}$`) takes seconds on a long value, where the Python is instant; tied to
  the start (`^[\s\S]{0,65535}$`) it is fast. A lookahead or lookbehind inside a repeat can
  take time in proportion to the square of the text's length.
- **`\p{L}` and the other Unicode categories** in a `pattern` go by Go's Unicode 17, and by
  Unicode 15.1 in Python 3.13, so a character added between the two is a letter here and
  not there.

## The network

- **Certificates.** Go verifies against the machine's own store (where IT installs a
  TLS-inspecting proxy's root), with `ca_bundle` added, and has no public roots of its own,
  as the Python `ldo` has from certifi. `network test` says so: its `Certificates` line
  reads "this machine's store", and its JSON has `system_store` and `extra` (the
  certificates `ca_bundle` adds) in place of the Python's `public`, `system` and `extra`
  counts. The Azure CLI, which trusts one file alone, is still handed a bundle of the
  machine's certificates and `ca_bundle`'s, as the Python hands it.
- **The operating system's proxy setting** (Windows and macOS) is not read: name the proxy
  with `LDO_PROXY_ADDRESS`, `proxy` or `HTTPS_PROXY`.
- **A certificate that does not verify.** `network test` names its issuer from the
  certificate Go hands back with the error, rather than connecting a second time as the
  Python does, and says so when a server answers `https` in plain HTTP.

## Logic App definitions

- **Where the Python stops with a traceback, `ldo-go` gives the error.** An expression the
  evaluator cannot finish for a reason of Python's own (a result too big to hold, a value
  that holds itself) ends `logicapp eval` with Python's name for it and its words, as an
  error rather than a traceback, even where `--show` leaves out the step that holds such a
  value and the Python's run goes on.
- **Very large values.** A whole number of more than 4,300 digits written in an expression
  is read, where the Python refuses it; `range()` and repeated text stop at 16,777,216
  items, where the Python goes on while memory lasts; and an expression nested hundreds
  deep is read, where the Python gives up.
- **`NaN` and `Infinity` in a definition** are read and checked as the Python reads them,
  but `logicapp diff -o json` and `logicapp validate` refuse such a definition, where the
  Python writes `NaN`. JSON has no such number, and Azure takes neither.

## Testing detections and hunts offline

- **The scratch database** each run makes in the Kusto emulator, and drops, is named
  `ldo_go_` and 12 hexadecimal digits, where the Python's is `ldo_` and the digits: Kusto
  does not take a hyphen in a name.
- **Odd times in a test file.** Where the Python stops with a traceback (a time past the
  year 9999, a span longer than Python's `timedelta` holds, a case whose name is a list),
  `ldo-go` reports the case's problem at its line and column. A span that reaches back
  before the year 1000 is written with four digits (`0125-08-11`), where the Python on
  Linux writes `125-08-11`.

## Copilot agents

- **Zips.** An encrypted or damaged one is refused as the Python refuses it, but the reason
  names the file in it, where the Python gives its zip reader's own words. `ldo-go` also
  refuses a file packed with bzip2 or LZMA, which the Python reads, and one shorter than the
  zip says it is, which the Python takes.

## Azure Policy offline

- **Where the Python stops with a traceback, `ldo-go` gives the error.** `int()` of an
  infinite number and `addDays()` past the year 9999 fail the evaluation, as any other
  function Azure cannot finish does. A function of the policy's own (`field()`,
  `parameters()`, `current()` and the rest) given the wrong number of arguments fails the
  evaluation too, and any function's message says so in Go's words after the colon
  (`substring() was given a string: it takes from 2 to 3 argument(s), not 1`), where the
  Python names its own function's missing argument.
- **Very large values.** `range()` and `padLeft()` stop at 16,777,216 items, where the
  Python goes on while memory lasts. `div()` of whole numbers past 2^53 is exact
  (`div(9007199254740993, 1)` is `9007199254740993`), where the Python divides as floating
  point and gives `9007199254740992`.
- **Digits.** A number in an expression, and the text `int()` and `float()` read, is written
  in ASCII digits; the Python also takes any other script's digits (`int('٣')` is 3).
  Resource Manager's own evaluator is .NET, which takes ASCII digits alone.
- **`uri()`** joins with Go's URL rules, so it escapes what a URL cannot hold (`b c` becomes
  `b%20c`) and fails on a base with a broken escape (`%zz`), where Python's `urljoin` keeps
  the text as it is.
- **`ipRangeContains()`** takes a network as an address and a prefix length
  (`10.0.0.0/8`), a range (`10.0.0.1-10.0.0.9`) or one address, as Microsoft's page shows,
  but not an address with a netmask (`10.0.0.0/255.0.0.0`), which Python's `ipaddress` also
  takes.
- **Times.** `addDays()` reads the ISO 8601 forms Azure writes and people type: a date
  (`2026-01-31` or `20260131`), a time to the microsecond (a longer fraction is cut), and
  `Z` or an offset. The rarer forms Python's `fromisoformat` also takes, such as a week date
  (`2026-W05-6`), fail the evaluation.

## Terraform policies

- **Where the copies go.** `terraform policy test`, `check` and `fmt` work on copies in the
  folder that `TMPDIR` names (`TMP` on Windows), or the system's own when it names none. One
  that is not there, or that nothing can be written to, is an error that says so, where the
  Python goes on to the next temporary folder it knows.
- **Told to stop** while `test` or `check` runs the tests in the copies, `ldo-go` stops every
  `tfpolicy` it has started and removes the copies. The Python first waits for those runs to
  end, unless they are told to stop as well, as they are by Ctrl-C on a terminal.

## Commands that write

`xdr incidents assign`, `status`, `classify`, `close`, `comment` and `tag`, `jira assign`,
`transition`, `label` and `comment`, `pim activate` and `deactivate`, `copilot apps publish`,
and `snow sir raise` plan, refuse, send and report as the Python's do: the same table, notes,
warnings, exit codes and requests, and the incident commands pass the cases both tools share.
What differs:

- **An option a command needs.** One left out is refused as `invalid value for --to: --to is
  required`, where Typer says `Missing option '--to'`, and `give one of --to, --me or
  --nobody` comes without Typer's `Invalid value:` before it. Both exit 2. These are checked
  by the command, after `-o`, `--sort` and `--max-changes`, so with two mistakes at once the
  one named can differ.
- **How a request is written.** A JSON body is compact, and Jira's query parameters go in
  alphabetical order; the names and values are the Python's.
- **Odd input.** An incident id of more than 4,300 digits stops the Python with a traceback
  and is sent by `ldo-go`. A Jira key with a letter Go and Python put into upper case
  differently (`opß-1`) is asked for as `OPSS-1` by the Python and refused as no key here.
  Jira's `errorMessages` as anything but a list is passed over, and the errors it names by
  field are still shown.
- **PIM.** The object id of whoever is signed in is read from a token for the resource the
  Resource Manager client itself uses, where the Python asks for the same address without
  its last `/`: the same sign-in either way. Three messages quote what was given in double
  quotes where the Python uses single ones (`cannot read the duration "soon"`, `not an
  object id: "..."`, and the reason a scope is no Azure scope), and `--for` in another
  script's digits (`²h`) is refused as a duration that cannot be read, where the Python says
  it has no unit.

## Logs

OTLP records carry the message, its level, the attributes and the trace context as the
Python's do, but not the Python's `code.function.name`, `code.line.number` or `exception.*`
attributes. The `logger` of a JSON record and the scope of an OTLP one is `ldo-go`, where the
Python's is the part of it that wrote the record. With `-vv`, a line about another program
names it and its subcommand (`running tfpolicy test`), where the Python's gives its whole
command line.

## Smaller things

- **Profiles come by name.** `profiles` and `secret list` show them in alphabetical order, where
  the Python `ldo` keeps the config file's.
- **Help and usage errors.** `--help` is cobra's, not Typer's panels; the text is the same,
  with what Typer shows in a panel of arguments as a last paragraph, and an option's
  environment variable in its own help (`Default: $LDO_KUSTO_ENGINE, else ...`). A command
  line that cannot be read (an unknown option, a value out of range) is refused in cobra's
  words, with the Python's exit code, 2. cobra also takes what Typer refuses:
  `--colour=false`, `-o=json`, a root option written after the command, and `-p` on the
  commands that use no profile (`profiles`, `az whoami`, `terraform sort`, `logicapp check`
  and the like), which pass over it and leave it out of their help.
- **Shell completion** comes from `ldo-go completion bash` (or `zsh`, `fish`, `powershell`),
  which writes the script, where the Python has `--install-completion`. It completes commands
  and options, and not the names of profiles, which the Python also completes.
- **Whole numbers on the command line** are read as Go reads them: `--indent 010` is 8,
  where the Python reads 10.
- **A request that gets no answer** is reported with Go's own words for why (`Post
  "http://localhost:8080/v1/rest/mgmt": dial tcp 127.0.0.1:8080: connect: connection
  refused`), where the Python names its exception (`ConnectionError`).
- **Ctrl-C** ends a command with `error: interrupted`, where the Python says nothing. Both
  exit 130.
- **Output that is not taken.** When what reads it ends first, as `head` does, a signal ends
  `ldo-go`, which a shell shows as 141, where the Python exits 1. With stderr on a full disk
  the Python stops at its first message, and `ldo-go` goes on without them.
- **The page `-o html` writes from a terminal** can be read by its owner alone (mode 600),
  where the Python's has the mode of any new file.
- **Programs on `PATH`.** One found through a part of `PATH` that is empty or relative, such
  as `.`, is not run, as Go has it, so that a folder cannot bring a program of its own: the
  error is the one for a program that is not on `PATH`. The Python runs it.
- **Case.** Sorting and matching fold case the way Go's `strings.ToLower` does, which agrees
  with Python's `casefold` for everything but a few letters such as `ß`.
- **Paths on Windows.** The Python's answers were recorded on Linux, and on Windows a path
  a message names is Go's to clean: `a\..\b` is written `b`, where Python's `pathlib` keeps
  the `..`. Files under a folder are sorted with case mattering (`B.json` before `a.json`),
  where `pathlib` on Windows ignores case, and reading a folder as a file is refused with
  Windows' words (`[Errno 1] Incorrect function.`) rather than the Python's
  (`[Errno 13] Permission denied`).
- **Line ends.** A Terraform file is split on `\n` (and so `\r\n`); Python's `splitlines`
  also splits on rarer line breaks such as a form feed.

## What it does not have

- **No library.** The Python `ldo` can be imported; `ldo-go`'s packages are `internal`, so
  it is a command and nothing else.
- **No container images or packages.** A release carries a binary for each platform, which
  needs nothing installed beside it; `go install` works too.
- **No rebrand.** The Python's `just rebrand` renames the whole project. Here every name
  lives in `internal/core/brand`, so a copy under another name changes that file, but no
  recipe does it for you.
- **No Terraform for the app registration.** `deploy/app-registration` in the Python's repository makes
  the app, and the one app serves both: see
  [your own app registration](authentication.md#your-own-app-registration).
- **No GitLab mirror.** The Python's repository is mirrored to GitLab and has a GitLab CI of
  its own; this one has GitHub's workflows only.
