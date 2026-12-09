# Delivery profiles

Delivery profiles make repository-specific process visible without turning each
step into a ticket status. A repository publishes an immutable contract;
Bitwing pins the selected version for each ticket/repository pair, records timed
attempts, and requires only the profile's explicit delivery decision at close.

Bitwing does not run a prompt, resolve a policy reference, inspect private
policy contents, or spawn an actor. Sparkwing, a lead agent, or another executor
does that work and records its proof through the existing workflow-evidence
ledger.

## Definition and matching

Publish JSON with `bitwing delivery-profile publish --file profile.json`.
A definition contains:

- a stable key and append-only version;
- a selector with one repository (or `*`) and labels that must all be present;
- a priority used to choose between matching profiles;
- ordered stage definitions with required/optional status, actor profile,
  prompt, ordered public/private policy references, and workflow evidence kinds.

The highest-priority profile wins; at equal priority, an exact repository beats
`*`, then the most label-specific latest profile wins. An equal match is
rejected as ambiguous rather than selected by accident. Pinning snapshots
the complete definition, so later profile versions or ticket label changes do
not rewrite work already in flight.

```bash
bitwing delivery-profile list -o json
bitwing delivery-profile show --key sample-release --version 2
bitwing ticket status -i BW-n -s in_flight
bitwing ticket contract show -i BW-n -o json
```

The transition resolves the primary repository plus every non-withdrawn
cross-repository delivery. Tickets with no matching profiles keep working
without a contract.

## Timed attempts and evidence

Stages overlap and repeat; they are events, not queue columns. A holder is an
opaque execution identity. A success can cite existing `ticket evidence`
records by numeric ID, and each evidence kind required by the pinned stage must
be present. Bitwing returns the evidence payload but does not interpret it.

```bash
bitwing ticket evidence -i BW-n --kind review-pass --revision abc --payload '{"receipt":"sparkwing://run/44"}'
bitwing ticket stage start -i BW-n --stage review --holder review/session-7 --revision abc
bitwing ticket stage complete -i BW-n --run 9 --holder review/session-7 --outcome success --evidence 31
bitwing ticket stage list -i BW-n -o json
```

Every attempt records start and completion times, holder, disposition, evidence
references, and optional opaque revision/release identities. Valid dispositions
are `success`, `failed`, `waived`, and `not_applicable`. Failed, waived, and
not-applicable attempts require a reason. A later failed repeat does not erase a
prior successful disposition.

Only a required stage named `delivery-decision` blocks successful ticket
completion. It needs a success, waiver, or not-applicable disposition. Other
stages stay visible without becoming universal gates. Cancellation does not
require a delivery decision.

Moving a ticket to `in_flight` snapshots the matching profile for its repository
and every active delivery. A non-empty repository associated later gets its
snapshot in the same transaction as that association, even when the ticket is
ready or in flight. `ticket evidence` and `ticket stage start` take the same
snapshot when a ticket has none, so recording proof never depends on the
transition having run first. Repositories with no matching profile remain
uncontracted. Use `ticket contract opt-out --reason <why>` when a matching
profile does not fit the work; an opt-out survives an on-demand pin. Manual
`contract pin` clears an opt-out and exists as a repair path.

## Closing a ticket in one command

The close is the move to done with its paperwork attached. Give `ticket status
-s done` a closing report and it runs the whole sequence: in_flight, the
delivery-decision evidence, every required stage that still blocks completion,
the report, and done. The report is validated first, so an incomplete one
changes nothing. Optional stages stay open: the move settles only what would
refuse it.

The report owes Summary, Done, Not done, Follow-ups, Decisions and tradeoffs,
and Outbound Communications, each with content or `none`. Unit and Manual are
scaffolded and optional. A rejection names the headings still missing.

```bash
bitwing ticket report --scaffold -o plain > report.md
bitwing ticket status -i BW-n -s done --report-file report.md
```

Without a report, a blocked move to done is refused and names the flag. A report
with any other target status is a usage error.

## Visibility and API

`ticket contract show`, `ticket timeline`, and the ticket dashboard render the pinned
contract and attempts. Contract JSON includes open obligations plus per-stage
and per-holder elapsed milliseconds.

HTTP routes mirror the CLI:

- `GET` and `POST /api/work/delivery-profiles`
- `GET /api/work/delivery-profiles/{key}?version=N`
- `GET /api/work/tickets/{key}/delivery-contract`
- `POST /api/work/tickets/{key}/delivery-contract/pins`
- `POST /api/work/tickets/{key}/delivery-contract/opt-outs`
- `GET /api/work/tickets/{key}/stages`

## Report input and delivery receipts

Write report sections as peer headings, normally `## Summary`, `## Done`, and
the other scaffold headings. Nested headings and fenced code remain inside
the enclosing section. Duplicate section names, including annotated variants,
are rejected. An empty `--body` or `--body-file` is an error. Omit both flags to
read the latest report.

`--author` names the writer of a report or a status change with a report file.
Submitting another report appends a comment and makes it the latest report,
even after the ticket is done. Prior reports remain in comment history.

```sh
bitwing ticket report -i BW-n --body-file report.md --author builder
bitwing ticket status -i BW-n -s done --report-file report.md --author builder
```

Repeating a delivery withdrawal keeps its first recorded reason. The command
response and comment use that stored reason.
