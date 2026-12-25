# Privileged Identity Management

[Back to the docs](README.md)

```bash
ldo-go pim eligible                                # roles you can activate, in all three areas
ldo-go pim active --permanent-only                 # standing access: active roles with no end date
ldo-go pim requests --pending                      # your requests still waiting
ldo-go pim approvals                               # requests waiting for you to approve
ldo-go pim eligible --azure --user ana@corp.example
ldo-go pim settings "Global Administrator"                         # an Entra role
ldo-go pim settings Owner --scope /subscriptions/<id>              # an Azure role
ldo-go pim settings --group "Platform Admins" --owner              # a PIM for Groups group
ldo-go pim activate "Global Reader" --reason "Reviewing sign-in logs"        # says what it would ask for
ldo-go pim activate "Global Reader" --reason "Reviewing sign-in logs" --write
ldo-go pim deactivate "Global Reader" --write
```

Each command covers Azure resource roles (`--azure`), Entra roles (`--entra`) and PIM for
Groups (`--groups`): all three unless you pick. An area that cannot be read shows as a
warning with the reason, and the others still show. `settings` shows the longest activation,
whether MFA, a justification, a ticket or approval is needed, and who approves. Those
commands only read. Two more activate and deactivate a role of your own, and send nothing
until they are given `--write`: see [below](#activating-and-deactivating). Nothing here
approves a request, or gives anyone a role.

Azure resource PIM works with the Azure CLI's token. The Entra and group areas need an
`interactive` or `device-code` profile with
[your own app registration](authentication.md#your-own-app-registration), and the tenant
needs Entra ID P2. For those two areas, `requests`, `approvals`, `activate` and `deactivate` need the
app to have `pim` in its `write_areas`: Microsoft has no permission that only reads the requests.

## Activating and deactivating

```bash
ldo-go pim activate "Global Reader" --reason "Reviewing sign-in logs"                 # an Entra role
ldo-go pim activate "Global Reader" "Security Administrator" --reason "On call" --write
ldo-go pim activate Owner --scope /subscriptions/<id> --reason "Change 123" --for 2h   # an Azure role
ldo-go pim activate --group "Platform Admins" --reason "On call"                       # a group
ldo-go pim activate --group "Platform Admins" --owner --reason "On call"               # its ownership
ldo-go pim activate "Global Reader" --reason "Change 123" --ticket CHG123 --ticket-system ServiceNow
ldo-go pim deactivate "Global Reader"
ldo-go pim deactivate Owner --scope /subscriptions/<id> --write
```

`activate` asks PIM to make active a role you are eligible for, and `deactivate` ends one you
activated before its time is up. They act for whoever is signed in and nobody else: there is
no `--user`. Roles are named as `settings` names them: an Entra role by its name, an Azure
role by its name with the `--scope` it is yours at, a group with `--group` (and `--owner` for
its ownership). Each argument is one role, so a name with a space in it is quoted. One run
takes several roles of one kind.

Without `--write` nothing is sent: the command says what it would ask for and exits 3 when
there is something to activate or deactivate. Either way it first reads how each role stands
(your eligible roles, your active ones and your requests) and what its settings ask, and
plans every request before it sends any:

- A role that is active already is left alone, and so is one whose request is waiting for
  approval, so a command run twice asks once.
- A role you are not eligible for stops the run with nothing sent, and says where the role
  is yours when it is yours somewhere else. An Azure role is activated at the scope its
  eligibility is at: one given at a management group is activated there.
- `--for` says how long (`8h`, `30m`, `1h30m`). Without it a role is active for the longest
  its settings allow, as the portal offers. Longer than that stops the run.
- A role whose settings want a ticket stops the run unless `--ticket` gives its number.
- `--reason` is always needed to activate, whether or not the role's settings ask for one.
- One run sends 20 requests at most. With more than that to send, `--write` sends none:
  raise the limit with `--max-changes`.

A role that needs approval is asked for and then waits: the run shows `waiting for approval`
and exits 3, its approvers are told by PIM, and a later run finds it active. An Entra role
that is yours at more than one directory scope (the whole directory and an administrative
unit, say) needs `--directory-scope` to say which.

`deactivate` only ends what was activated. A role assigned outright is left alone, with a
warning, and so is one activated less than five minutes ago, which Microsoft refuses to
deactivate. A role that is not active is as asked already.

An Azure role cannot be activated again for about three minutes after it is deactivated: Azure
still lists it, and refuses with `RoleAssignmentExists`. `activate` says so and sends nothing.
Until then `ldo-go pim active` shows the role as Azure lists it, assigned with no end.

What these commands cannot do for you:

- **MFA.** PIM checks that your sign-in did MFA when the role asks for it. If it did not, the
  request is refused, and the error says to sign in again with MFA.
- **Authentication context.** A role that asks for a Conditional Access authentication context
  may be refused, since `ldo-go` cannot answer the challenge: activate that role in the portal.
  `ldo-go pim settings` shows which roles ask for one.
- **Approving.** `ldo-go pim approvals` lists what waits for you; approve it in the portal.
- **The Azure CLI's old token.** After a role is activated, the Azure CLI may go on handing
  out a token from before for up to an hour: see
  [authentication](authentication.md#when-a-sign-in-lapses).

Each request is sent once. After a timeout or a server error it is not sent again, in case it
was taken: run the command again, and it reads how the role stands before it asks.

The permissions are those of the reading commands: an Azure role needs only its eligibility
and the Azure CLI's sign-in, and an Entra role or a group needs the scopes
[permissions](permissions.md) lists for `pim`. Microsoft's reference shows the request that
activates a role in full for all three APIs. It names the one that deactivates without
showing it, and does not list the errors for a missing MFA or authentication context, so
those parts follow the reference's property lists and are the least proven here.
