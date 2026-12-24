# Terraform modules and policies

[Back to the docs](README.md)

`ldo-go terraform` keeps a Terraform (or OpenTofu) module's files tidy the way its README
expects: its variables and outputs in name order, and a README made of a hand-written
`HEADER.md` above the tables terraform-docs writes. It also checks
[Terraform policies](#terraform-policies) and their tests. `sort`, `docs` and `policy fmt` are
the only `ldo-go` commands that change files, and only the files of the folders named; nothing
here signs in anywhere, plans or applies.

```bash
ldo-go terraform sort                        # this folder's variables.tf and outputs.tf, then terraform fmt
ldo-go terraform sort --inputs               # only variables.tf
ldo-go terraform sort --outputs              # only outputs.tf
ldo-go terraform sort -r                     # and every folder beneath: examples/, modules/
ldo-go terraform sort network.tf             # the variables and outputs in any .tf file
ldo-go terraform sort -r --check             # change nothing; exit 3 when a file is out of order
ldo-go terraform docs                        # README.md from HEADER.md and terraform-docs
ldo-go terraform docs -r                     # and each folder beneath with a HEADER.md of its own
ldo-go terraform docs -r --check             # change nothing; exit 3 when a README is out of date
```

A module's usual upkeep, as a `just` recipe in the module's own repository:

```text
docs:
    ldo-go terraform sort -r
    ldo-go terraform docs -r
```

## Sorting variables and outputs

`terraform sort` puts the `variable` blocks in each folder's `variables.tf` and the `output`
blocks in its `outputs.tf` in name order, ignoring case, which is the order terraform-docs
lists them in a README. Given a `.tf` file instead of a folder, it sorts that file's
variables and outputs. `--inputs` or `--outputs` sorts only the one.

Only the blocks move. A comment directly above a block (with no blank line between) moves
with it; everything else in the file, the blank lines between blocks included, stays where
it was. It reads the file the way Terraform does, as far as blocks go, so a `}` in a
heredoc description, a string, a `${ }` template or a comment never ends a block early,
and one-line blocks (`variable "tags" {}`) sort like any other. A file whose braces do not
balance is refused, as Terraform would refuse it, and left alone.

It then runs `terraform fmt` on what it sorted (`fmt -recursive` with `-r`), or OpenTofu's
`tofu fmt` when `terraform` is not on `PATH`. With neither, the files are still sorted, and a
warning says `fmt` was not run; `--no-fmt` skips it. Hidden folders such as `.terraform`
(the modules `terraform init` downloaded) are never looked in.

`--check` changes nothing: it lists each file, and exits 3 when any is out of order, for a
pipeline.

## The README

`terraform docs` writes each module's `README.md` in two parts:

```text
[HEADER.md: the title, what the module is for, a usage example, written by hand]

<!-- BEGIN_TF_DOCS -->
[the requirements, inputs and outputs tables, written by terraform-docs]
<!-- END_TF_DOCS -->
```

It puts `HEADER.md` at the top of the README, keeping the section between the markers (and
anything after it), then runs [terraform-docs](https://terraform-docs.io) to write that
section. terraform-docs is not part of `ldo-go`: install it and have it on `PATH`, and `ldo-go`
says how when it is not. It reads the module's own `.terraform-docs.yml` when there is one,
and otherwise writes a Markdown table. A folder without a `HEADER.md` keeps its README's own
top, and a README without the markers has them added at the end.

With `-r`, every folder beneath with a `HEADER.md` of its own (an example, a submodule) is
written too. `--header` and `--readme` name other files, found in each folder. `--check`
changes nothing, and exits 3 when a README is out of date: when its top is not `HEADER.md`,
or terraform-docs would write its tables differently.

## Terraform policies

[Terraform policy](https://developer.hashicorp.com/terraform/policy) is HashiCorp's language
for saying what a resource, a module or a provider has to look like. The policies are in files
ending `.policy.hcl`, and their tests in files ending `.policytest.hcl`: each test is a mock, a
resource written by hand that has to meet the policies or to break one. HashiCorp's `tfpolicy`
validates and tests them with no Terraform run, but it passes a good deal that proves nothing,
such as a policy that can never fail, a test that never runs and a folder with nothing in it.
`ldo-go terraform policy` runs it, and finds those too.

```bash
ldo-go terraform policy check              # every check below, on policies/ and tests/
ldo-go terraform policy lint               # what the Libre DevOps standard asks for
ldo-go terraform policy validate           # tfpolicy validate, on every folder that holds policies
ldo-go terraform policy test               # tfpolicy test, and whether a test would notice each policy going wrong
ldo-go terraform policy fmt                # give the files the layout of terraform fmt
ldo-go terraform policy fmt --check        # change nothing; exit 3 when a file is not formatted
ldo-go terraform policy check infra/policies --tests infra/checks    # folders with other names
```

`check` runs `fmt --check`, `lint`, `validate` and `test`, each whatever the others find, but no
tests when any policy is not valid. It needs no credentials, so it can be one step of a pipeline.

### What it needs

| Command | On `PATH` |
| --- | --- |
| `lint` | nothing: it only reads the files |
| `validate`, `test`, `check` | [tfpolicy](https://developer.hashicorp.com/terraform/policy/install) |
| `fmt`, `check` | `terraform`, or OpenTofu's `tofu` when that is not there |

None of these is part of `ldo-go`, which says how to install one that is missing. Use the same
version of tfpolicy everywhere: a new one can change what a policy means.

tfpolicy asks the provider registry about the providers each time it runs, and downloads one
the first time, to read its schema. Behind a proxy it needs `HTTPS_PROXY`: the proxy given to
`ldo-go` alone (`LDO_PROXY_ADDRESS`, or `proxy` in the config file) does not reach it. It also
starts any plugin and sends any HTTP request that a policy asks for, so run it only on policies
you trust.

No plan is read. HCP Terraform and Terraform Enterprise judge those, with the folder in a
policy set.

### Which files

The policies are in the folder `policies` unless you name another, and in the folders beneath
it. Hidden folders, such as `.terraform`, are passed over, and so are links to other folders,
which `lint` warns about. tfpolicy reads one folder at a time and never looks below it, so each
folder that holds policies is run by itself.

The tests are in `tests` beside that folder when there are any there, and in the folder of the
policies when there are not. `--tests` names another folder. It is laid out as the policies are:
the tests of `policies/network` are in `tests/network`.

### What it finds

Each finding is a row: the file, or the folder when it is about all of it, the rule, and what to
do. With `-o json` it has the keys `check` (`fmt`, `lint`, `validate` or `test`), `file`, `line`
(null when it is about no line), `rule` and `message`. What tfpolicy says of a folder that fails
goes to stderr, as it said it.

`lint` checks what the
[Libre DevOps standard](https://libredevops.org/docs/documents/terraform-policy-standards) asks
for. tfpolicy accepts a policy without most of it.

| Rule | What it asks for |
| --- | --- |
| `enforce_missing` | a policy has an `enforce` block, or it does nothing |
| `error_message_missing` | an `enforce` block has an `error_message`, which tells whoever it stops why |
| `enforcement_level_missing` | a policy says its `enforcement_level`; without one, the level is mandatory |
| `provider_missing` | a file with resource or provider policies says which providers they are for |
| `provider_version_open` | a provider has a source, and a version with a lowest and a highest, such as `>= 5.0.0, < 6.0.0` |
| `input_incomplete` | an input has a type, a description and a default |
| `name_not_snake_case` | policies, inputs, locals and mocks are named in snake_case |
| `targets_missing` | a test file says which policies it tests, or every one in the folder judges it |
| `target_unknown` | a target is the whole name of a policy file that is there, because a folder or part of a name matches others too |
| `mock_repeated` | two mocks of one type in a file do not share a name |
| `mock_never_runs` | a mock that expects a failure is not skipped, or it is never judged |
| `file_not_read` | a policy or test file is HCL and has the exact ending, or it is passed over |
| `file_unreadable` | a policy or test file is HCL that can be read |

The other checks find these:

| Rule | Check | What is wrong |
| --- | --- | --- |
| `not_formatted` | `fmt` | the file is not in the layout of `terraform fmt`, or `terraform fmt` cannot read it |
| `not_valid` | `validate` | tfpolicy refuses the policies of the folder, or could not check them |
| `tests_fail` | `test` | a test in the folder fails, or tfpolicy could not run them |
| `no_tests` | `test` | the policies of the folder have no tests |
| `tests_never_run` | `test` | the test file belongs to no folder of policies |
| `condition_can_be_true` | `test` | no test depends on the condition failing, or it can never fail |
| `condition_can_be_false` | `test` | no test depends on the condition passing |
| `filter_can_be_true` | `test` | no test depends on what the filter leaves out |
| `enforces_nothing` | `test` | the policy has no condition, so there is nothing to test |

### Whether a test would notice

A test that passes shows that a policy and a mock agree. It does not show that the test would
notice if the policy went wrong: a mock that has to fail does so whichever policy it breaks, and
a mock that no policy looks at always passes. So once the tests of a folder pass, `test` runs
them again in a copy, with one thing changed each time, and one of them has to fail:

1. Each condition is fixed to `true`, so a mock that has to break the policy no longer does.
2. Each condition is fixed to `false`, so a mock that meets the policy is refused.
3. Each filter is fixed to `true`, so the policy judges what it should leave alone.

When they all still pass, no test depends on that condition or filter, which is a finding at its
line. A condition written as `true` can never fail, so it is a finding as it stands. One written
as `false` is a ban, which nothing has to meet, so it is only fixed to `true`. A filter written
as `true` leaves nothing out, and is left alone.

A policy that never fails without another one cannot be told apart from it: whatever breaks one
that asks for at least 30 days also breaks one that asks for 90. Give it a file and tests of its
own.

Your files are never changed, and the copy is removed at the end. It holds the policies, the
tests and the plugins they name by a path, so tests that read any other file cannot be checked
like this. That is an error, and so is tfpolicy losing the registry half way. Each is about one
folder, and the others are still checked.

### Options

- `--exclude RULE` leaves out a rule of `lint`, and can be given again for another.
- `--allow-untested` says in a warning what no test depends on, and which policies have no tests
  or no condition, and does not count them. It is for bringing in tests a few at a time.
- `--stage setup` judges the policies as Terraform initialises, for module and provider policies
  that are meant for that. The default is `plan`.
- `--input NAME=VALUE`, which can be given again, and `--input-file FILE` give the inputs of the
  policies a value for the tests. tfpolicy says nothing about a name that no policy has.

### Exit codes

| Code | When |
| --- | --- |
| 0 | nothing was found |
| 3 | anything was found, or `fmt --check` has a file to change |
| 1 | there are no policies, a folder, a file or a tool cannot be used, or nothing was found but not every folder could be checked |
| 2 | an option or its value is wrong |

### Their layout

`terraform fmt` passes over these files, going by their ending. `policy fmt` runs it on copies
that have an ending it takes, writes back the files that differ, and says which changed. When
it cannot read one of them, it says why and changes none.
