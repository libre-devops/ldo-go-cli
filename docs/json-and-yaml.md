# JSON and YAML

[Back to the docs](README.md)

`ldo-go json` works with JSON from anywhere: `az rest`, curl, a file, or a folder of them: it
shows, gets values out of, checks and merges it. Each command reads one document, or several
one after another (JSON Lines, or pretty-printed
documents written back to back, as jq reads them). `ldo-go yaml` shows YAML, gets values out of
it and checks it the same way ([YAML](#yaml), below). Nothing here touches the network.

```bash
az rest --url "https://graph.microsoft.com/v1.0/me" | ldo-go json show
ldo-go json show response.json --sort-keys
ldo-go graph get me -o json | ldo-go json show --yaml         # as YAML
ldo-go json show events.jsonl --compact                    # one line each
ldo-go json show big.json --colour | less -R               # keep the colour through a pager
pbpaste | ldo-go json show --repair                        # nearly JSON, fixed, each fix noted
ldo-go json get rule.json query | ldo-go xdr hunt             # one value, as plain text, piped on
ldo-go json get export.json properties.definition --expand # JSON held in a string, unpacked
ldo-go json get exports/ properties.state                  # each file under a folder: a table
ldo-go json check exports/                                 # what is not JSON, and what readers lose
ldo-go json check rules/ --schema rule.schema.json         # and what breaks a JSON Schema
ldo-go json merge rule.json prod.json --strict             # a file laid over another, no new keys
ldo-go json merge resource.json changes.json --patch       # a merge patch: null deletes
ldo-go json merge base.json prod.json --changes            # what each file changed, not the result
```

## Showing

`show` indents JSON, and colours it on a terminal: keys, strings, numbers and booleans each
have a colour, and brackets take the banner's rainbow by how deeply they nest. Piped on, it is
plain JSON. `--yaml` writes YAML instead, quoting any string a YAML reader could take for
something else (`yes`, `no`, `null`, `010`, `1.0`, `12:30`, `2026-09-24`, `@odata.context`),
so YAML 1.1 readers (PyYAML, so yamllint and Ansible), YAML 1.2 readers (yq) and Terraform's
`yamldecode` read back exactly what the JSON held, and writing multi-line strings as blocks
that keep their ending exactly.

## Repairing

JSON that is nearly JSON is refused, saying where it broke and whether `--repair` would fix
it. `--repair` (on `show` and `get`) fixes what people paste and tools half-write, and notes
each fix on stderr as `file:line:column`:

| Written | Becomes |
| --- | --- |
| `// comments` and `/* block comments */` | nothing |
| a trailing comma: `[1, 2,]` | `[1, 2]` |
| `'single-quoted strings'` | `"double-quoted strings"`, with `\'` read as a quote |
| unquoted keys: `{name: 1}` | `{"name": 1}` |
| Python's `True`, `False`, `None`, and JavaScript's `undefined` | `true`, `false`, `null`, `null` |
| `NaN`, `Infinity`, `-Infinity` (JSON cannot hold them) | `null` |
| documents run together on one line: `{"a":1}{"b":2}` | two documents |

Nothing inside a string is touched, so `"https://example.com"` keeps its `//`. Anything else
(two commas in a row, an unquoted value) is still an error, at its place in the text as given.

`--expand` unpacks strings that hold a JSON object or array, however deep, as a Logic App's
definition or an ARM property often arrives. A string that only looks like one (an ARM
expression such as `[concat('a', 'b')]`) is left as it is.

## Getting values

`get` takes a source (a file, a folder, or `-` for stdin) and a path:

| Path | Gets |
| --- | --- |
| `alert.severity` (or `.alert.severity`) | a key inside a key |
| `alert.mitre[0]`, `items[-1]` | an item of a list, from 0; a negative one counts from the end |
| `alert.mitre[].tactic` | each item's tactic; `[]` on an object takes each value |
| `["@odata.context"]`, `['display name']` | a key a plain name cannot spell |
| `.` | the whole document |

From a file or stdin, each value comes out on its own: text as it is, with no quotes or
escapes, so it pipes straight into another command, and anything else as JSON (indented when
there is one value, one per line when there are several). From a folder (every `.json` file
under it), or with `-o`, it is a table of `FILE`, `PATH` and `VALUE`; `-o json` writes
`file`, `path` and `value`, the value being whatever is at the path. When nothing is there,
the error says what is: the keys of the object, or the length of the list.

## Checking

`check` takes files, folders (every `.json` file under each) or `-`, and lists each problem
with its line and column. It exits 3 on an error, or with `--strict` on a warning, so a build
step can gate on it.

| Rule | Severity | What it finds |
| --- | --- | --- |
| `comment`, `trailing-comma`, `single-quote`, `bare-key`, `literal`, `non-finite`, `run-together` | error | what `--repair` fixes (the table above) |
| `not-json` | error | anything else that is not JSON |
| `duplicate-key` | warning | a key given twice in one object: readers keep one, most often the last, and say nothing |
| `case-only-key` | warning | keys that differ only in case: PowerShell's `ConvertFrom-Json` refuses them |
| `byte-order-mark` | warning | a byte order mark at the start: Python's `json` and Go's `encoding/json` refuse it |

`-o json` writes `file`, `line`, `column`, `severity`, `rule` and `message` for each.
`--schema FILE` checks each document against a JSON Schema too ([Checking against a
schema](#checking-against-a-schema), below).

## Merging

`merge` takes files in the order they apply: the first is the base, and each after it is laid
over what came before (`-` reads stdin, and a file of several documents gives each in turn).
The result is written as `show` writes it, so `--yaml`, `--sort-keys`, `--compact`,
`--repair` and `--expand` work the same. A folder is refused: the order matters, so name the
files (`overlays/*.json`, which the shell sorts).

| | Deep merge (the default) | Merge patch (`--patch`) |
| --- | --- | --- |
| an object over an object | merged key by key, all the way down | the same |
| a list over a list | replaced whole, or as `--lists` says | replaced whole |
| `null` | sets the value to null | deletes the key |
| anything else | the later value wins | the same |
| a document that is not an object | replaces what came before | the same |

`--patch` is RFC 7396's merge patch exactly: the PATCH body of Azure's REST guidelines and of
`kubectl patch --type merge`. Either way keys are case-sensitive, as JSON's are; the base's
keys keep their order and new keys follow in the order they come; and a value replaced by an
equal one (`1.0` over `1`) is no change, so the base's is kept.

`--lists` says what a list laid over a list does in a deep merge:

| Mode | Does |
| --- | --- |
| `replace` | the later list replaces the earlier one (the default) |
| `append` | the later list's items go on the end |
| `unique` | only the items not already there go on the end, compared as JSON (`1` is `1.0`) |
| `by-key=FIELD` | an object whose `FIELD` matches one already there is merged into it; anything else goes on the end |

`by-key` suits lists of named things (`by-key=name`, `by-key=id`), and it reaches lists
inside the items it merges.

`--strict` refuses a key a later file adds that nothing before it had, or deletes (with
`--patch`) when it is not there, names each one with its file, and exits 3. Without it a
misspelt key adds itself, and the change it meant never happens: `"frequncy": "PT0S"` laid
over a rule leaves the rule's frequency as it was.

`--changes` lists what each file added, changed and removed instead of the result, as
`PATH`, `CHANGE`, `FROM`, `TO` and `FILE`; `-o json` writes `path`, `change`, `from`, `to`
and `file`, `from` and `to` being the values themselves (null where there was none).

## YAML

`ldo-go yaml show`, `ldo-go yaml get` and `ldo-go yaml check` do for YAML what `json show`, `json get`
and `json check` do for JSON, with the same paths, the same tables, and the same `-o json`. A
folder stands for every `.yaml` and `.yml` file under it, and a file can hold several
documents, each started with `---`.

```bash
ldo-go yaml show pipeline.yml                          # as a reader gets it: anchors filled in
ldo-go yaml show deploy.yaml --json | jq .spec         # as JSON
ldo-go yaml get deploy.yaml spec.template.spec.containers[].image
ldo-go yaml get .github/workflows on                   # each workflow's triggers: a table
ldo-go yaml check custom-detections/ --strict          # what Terraform would read differently
ldo-go yaml check custom-detections/ --schema custom-detection.schema.json
```

`show` writes what a YAML reader gets from the file: anchors and merges filled in, each value
typed, and comments left out, as they are not data. It writes YAML as `json show --yaml` does,
quoting anything a YAML 1.1 reader would take differently, so what it writes reads the same
under either; `--json` writes JSON instead, and `--compact` puts each document on one line.

### What it reads

YAML is read as YAML 1.2 reads it, with its core schema, as yq reads it. YAML 1.1, which
PyYAML (so yamllint and Ansible) still reads, types more, and Terraform's `yamldecode` is a mix
of the two:

| Written | Here (YAML 1.2) | YAML 1.1 | Terraform |
| --- | --- | --- | --- |
| `true`, `True`, `TRUE`, `false`, `False`, `FALSE` | a boolean | a boolean | a boolean |
| `yes`, `no`, `on`, `off` | text | a boolean | a boolean |
| `y`, `n` | text | a boolean (but text to PyYAML) | a boolean |
| `null`, `Null`, `NULL`, `~`, or nothing | null | null | null |
| `010` | 10 | 8 (octal) | 10 |
| `0o17`, `0x1f` | 15, 31 | text, 31 | 15, 31 |
| `1_000` | text | 1000 (yq too) | text |
| `12:30` | text | 750 (minutes, in base 60) | text |
| `2026-09-24` | text | a date | the text `2026-09-24T00:00:00Z` |
| `.inf`, `-.inf`, `.nan` | infinity, NaN | the same | infinity, which a plan cannot hold; `.nan` is refused |

Terraform reads a key the same way, so the keys `on` and `yes` are both `"true"` to it, and
one replaces the other without a word. `check` (below) finds each of these.

- An anchor (`&defaults`) and its aliases (`*defaults`) are the same value, and a `<<` key
  merges a map, or a list of maps, into the map it is in: keys the map sets itself win, then
  the first map listed. `<<` is YAML 1.1's, not 1.2's, but GitLab CI and Docker Compose
  depend on it, so it is read. A quoted `"<<"` is an ordinary key.
- A key is text, as JSON's keys are: `1: a` gives the key `1`, and `true: b` the key `true`.
- A key given twice in one map is a warning with where both are, and the last one is kept.
- The tags `!!str`, `!!int`, `!!float`, `!!bool`, `!!null`, `!!map`, `!!seq` and `!` are read,
  and checked against what they are on: `!!int abc` is an error.

### What it refuses

Each is an error naming its line and column:

| Written | Why |
| --- | --- |
| a custom tag: `!Ref`, `!Sub`, `!reference`, `!vault` | it means something only to the tool it was written for |
| a YAML 1.1 tag: `!!timestamp`, `!!binary`, `!!set` | YAML 1.2's core schema has none of them |
| a list or map as a key, or an anchor, tag or alias on one | a key is text, as JSON's are |
| a tab in the indentation | YAML indents with spaces only |
| a `%TAG` directive | only `%YAML` is read, and a 1.x version other than 1.2 is a warning |
| an alias before its anchor, or inside what it names | it has nothing to stand for |
| aliases standing for more than 1,000,000 values in all | a YAML bomb (a billion laughs) |
| maps and lists nested more than 100 deep | as a guard, as with the aliases |
| a whole number of more than 4300 digits in decimal, however it is written | Python's own limit for reading or writing one, which `ldo-go` keeps so the two read alike |

JSON has no infinity or NaN, so `show --json`, and `get` but for one such value on its own
(which it writes as YAML does, `.inf`), refuse a value of `.inf` or `.nan`, saying where it
is.

### Checking YAML

`check` takes files, folders (every `.yaml` and `.yml` file under each) or `-`, and lists each
problem with its line and column, as `json check` does. It exits 3 on an error, or with
`--strict` on a warning, so a pipeline can stop a file Terraform would read differently from
what its author meant before it is planned.

| Rule | Severity | What it finds |
| --- | --- | --- |
| what is refused, above (`not-yaml`, `tag`, `tab-indent`, `complex-key` ...) | error | YAML that cannot be read: the first such place in a file, as reading stops there |
| `empty` | error | a file with no document |
| `boolean-word` | warning | `yes`, `no`, `on`, `off`, `y` or `n`, unquoted, as a value or a key: text here, a boolean to Terraform and YAML 1.1 |
| `date` | warning | a date or time, unquoted, as a value or a key: Terraform rewrites it as RFC 3339 text (with no fraction of a second), and YAML 1.1 makes a date of it |
| `number-form` | warning | a number YAML 1.1 reads differently: `010`, `08`, `0o17`, `1e3`, `12:30`, `1_000`, `0b101` |
| `non-finite` | warning | `.inf` (a Terraform plan cannot hold it) and `.nan` (Terraform refuses it) |
| `duplicate-key` | warning | a key given twice in one map: Terraform keeps the last, without a word |
| `yaml-version` | warning | a `%YAML` directive for a version other than 1.2 |

Each message says what each reader makes of the value, and how to write it so they all agree:
quoting a value keeps it text everywhere. `-o json` writes `file`, `line`, `column`,
`severity`, `rule` and `message`. `--schema FILE` checks each document against a JSON Schema
too (below).

## Checking against a schema

`--schema FILE`, on `ldo-go json check` and `ldo-go yaml check`, checks each document against a
JSON Schema as well, with nothing to install, and puts each problem in the same table at the
key or value at fault, so an editor's red line and the build's agree on where it is:

```bash
ldo-go yaml check custom-detections/ --schema custom-detection.schema.json --strict
ldo-go json check rules/ --schema rule.schema.json
ldo-go json check dist/logic-router.json --schema wdl
```

`--schema wdl` is Logic Apps' own schema of a workflow definition, corrected and shipped
([Logic Apps' own schema](logic-apps.md#logic-apps-own-schema)); a file called `wdl` is
`--schema ./wdl`.

```text
FILE          LINE  COLUMN  SEVERITY  RULE                MESSAGE
rule.yaml     3     1       error     schema-unknown-key  statuss: not a key here: did you mean status?
rule.yaml     8     13      error     schema-enum         alert.severity: critical is not one of informational, low, medium or high
rule.yaml     11    20      error     schema-pattern      alert.mitre[0].techniques[0]: T99 does not match ^T\d{4}(\.\d{3})?$
```

Each message starts with the path to the value, as the get commands read one, and ends with
the schema's own `description` of it, when it has one. A key the schema does not have names
the key it most likely meant, or lists those it has; a value not in an `enum` names the
nearest choice, and names a value it lists in several cases (`None`, `none`) once. Where a
value may take one of several forms (`anyOf`, `oneOf`), the message is about the form that
fits it best rather than every form: the form for its type, then the form whose fixed keys
(a key with a `const` or an `enum`, such as `type: Http`) its own keys match, then the form
with fewest problems. When every form fixes a key to other values, that key is the problem,
and the message names the values the forms allow (`type: Htpp is not one of Compose, Http
or Wait: did you mean Http?`). Forms that each name keys that are needed read as
`needs one of accounts, hosts, mailboxes or ips`.

| Rule | Severity | What it finds |
| --- | --- | --- |
| `schema-type` | error | a value of the wrong type (`type`) |
| `schema-enum`, `schema-const` | error | a value that is not one of those allowed (`enum`, `const`) |
| `schema-required` | error | a key that is needed and not there, at its map (`required`) |
| `schema-unknown-key` | error | a key that is not allowed (`additionalProperties: false`) |
| `schema-not-allowed` | error | a value where the schema allows none (`false`) |
| `schema-length`, `schema-pattern` | error | text too short, too long, or not matching (`minLength`, `maxLength`, `pattern`) |
| `schema-range` | error | a number out of range (`minimum`, `maximum`, the exclusive ones, `multipleOf`) |
| `schema-count`, `schema-unique` | error | a list or map with too few or too many entries, or a list with an item twice (`minItems`, `maxItems`, `minProperties`, `maxProperties`, `uniqueItems`) |
| `schema-any-of`, `schema-one-of`, `schema-not` | error | a value taking none of the forms it may, more than one where only one is allowed, or one it must not (`anyOf`, `oneOf`, `not`) |
| `schema-deprecated` | warning | a key the schema marks `deprecated`, quoting why |

It reads draft 7's keywords, and those later drafts share with it, including `allOf`, `if`,
`then` and `else`, `patternProperties`, `propertyNames`, `dependencies`, and `$ref` to `$defs`
or `definitions` in the same file. A schema using what it cannot check is refused, naming the
keyword and where it is, even when a `$ref` led there, rather than half checked: a `$ref` to
another file or a URL (nothing is fetched: copy what it names into `$defs`),
`unevaluatedProperties`, `prefixItems`, `contains` and `dependentRequired`. Annotations such
as `title`, `default` and `format` are passed over, as the specification says, and so is
`additionalItems` beside an `items` that is not a list, where it does nothing. A `pattern` is
read as JSON Schema writes them (ECMA 262's): `\d` is 0 to 9 only, and `$` is the end of the
text.

YAML's values are checked as YAML 1.2 reads them, as an editor's YAML extension does, so
`severity: High` fails an `enum` of `high` even where a tool reading the file normalises the
case. A key given twice is checked as readers keep it, the last. A file that is not JSON, or
cannot be read as YAML, is not checked against the schema: its errors are listed instead.
