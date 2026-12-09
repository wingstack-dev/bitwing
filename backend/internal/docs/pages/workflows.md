# Workflows

Named workflows are reusable checklists for procedures such as a release. Each
run keeps its template version, context, step outcomes, evidence, and audit
history. Starting a run creates no tickets or groups. The caller executes the
instructions; Bitwing records the results.

The displayed template version identifies the checklist revision. Record a
release or artifact version separately in the run title or context.

## Follow a checklist

```sh
bitwing workflow list
bitwing workflow show --name release-checklist
bitwing workflow start --name release-checklist --title "Release candidate" --context "Target version and source revision"
bitwing workflow next --run WR-n
bitwing workflow step --run WR-n --step preflight --status done --evidence-file evidence.md
bitwing workflow finish --run WR-n
```

`workflow next` shows the first unresolved step, including blockers. A step can
be pending, in_progress, blocked, done, or skipped. Done needs nonempty evidence;
blocked needs a note. Only optional steps can be skipped, with a reason in the
note. Starting or completing a step requires preceding required steps to be
done. Reset downstream work before reopening a required step it depends on.

`workflow finish` requires every required step done. Finishing the last step
does not finish the run automatically. Optional unresolved steps remain in the
record. `workflow cancel --run WR-n --reason "Superseded"` stops an attempt
without deleting its checklist or history. Finished and cancelled runs cannot
be edited; start another attempt when needed.

A run in progress with no event for more than 3 days is stalled. `bitwing
inbox` and the dashboard's Home show it as a `stalled` row naming the first
unresolved required step, its state, and how long the run has been idle, with
`workflow next --run WR-n` as the action. `bitwing info` adds `bitwing workflow
runs -s in_progress` to its next steps and counts the runs in `stalled_runs`.
Recording a step, finishing the run, or cancelling it clears the row.

`workflow run --id WR-n --history` reads the full record. `workflow runs` filters
by name, status, repository, or text and defaults to 50 summaries per page.
`--page` and `--limit` navigate the history. JSON lists are compact NDJSON;
selected detail commands include instructions and evidence. Plain output emits
template names, run keys, or the next step key for shell composition.

## Define a workflow

```sh
bitwing workflow publish --scaffold -o plain > workflow.json
bitwing workflow publish --file workflow.json --expected-version 0
```

Edit the scaffold with a stable kebab-case name and ordered steps. Each step
has a stable key, title, instructions, and a required flag. The dashboard at
`/workflows` provides the same template editing, run creation, step updates,
and finish/cancel actions. Publishing an edit creates a new version for future
runs; existing runs keep their original instructions. The template version in
an authoring file must be zero; the store allocates the published version.

Use `--expected-version` for template edits and `--expected-revision` for step
edits to reject a stale update. Step updates replace both evidence and note;
send their current values to retain them. `--evidence-file` and `--note-file`
accept a path or `-` for stdin. Start and step commands accept an optional
idempotency key: reuse it only to retry the same request, never for new work.

Evidence is a recorded claim, not an executed check. Workflow completion does
not grant permission to publish, deploy, spend money, or bypass a required
approval. Record the actual evidence and any blocker in the run.

## Ticket state machines


Bitwing can store immutable ticket state machines while keeping its built-in ticket lifecycle as the default.

Every ticket carries `workflow_key`, `workflow_version`, and `workflow_state`.
The version is pinned when the ticket is created: publishing a newer definition
does not reinterpret work already in flight. Existing databases migrate
idempotently to `ticket@1`, with their current `status` preserved as the pinned
state. For `ticket@1`, `status` mirrors the workflow state.

### Discover definitions and legal moves

```bash
bitwing ticket workflow list -o json
bitwing ticket workflow show --key ticket --version 1
bitwing ticket transitions -i BW-n --revision <commit> -o json
```

A definition contains only ledger facts:

- named states with display label, lifecycle order, terminal flag, queue section
  (`now`, `next`, or absent), and the `turn` the state seats (`agent`, `owner`
  for the human, or absent for neither party);
- named transitions with legal source states and one destination, each able to
  override the destination's turn;
- generic evidence kinds, optionally bound to the candidate revision.

A terminal state cannot declare a queue section or seat a turn, and a transition
cannot seat a turn on a terminal destination. This keeps terminality
authoritative for dependency readiness, default ticket lists, queue placement,
attention, and dashboard summary metrics even when a custom state
reuses a built-in name such as `done`. A transition-level turn override is
reconstructed from its durable occurrence after a blocker clears. Finished-work
acknowledgements and successful-completion metrics remain specific to
the default lifecycle's `done`; custom terminal states do not imply a success outcome.

It contains no agent identity, execution backend, model, prompt, or dispatch
policy. Evidence holders and extension references remain opaque.

### Publish and use a ticket workflow

`ticket workflow publish` appends a version from JSON. Omit `version` (or use zero) to
allocate the next version. A published `(key, version)` cannot be replaced.

```bash
bitwing ticket workflow publish --file workflow.json
bitwing ticket create -t "Run the import" --workflow import
bitwing ticket evidence -i BW-n --kind checks --revision <commit> --payload '{"ok":true}'
bitwing ticket transition -i BW-n --name complete --revision <commit> --idempotency-key complete/<commit>
bitwing ticket transition-occurrences -i BW-n -o json
```

Revision-bound evidence recorded for an older commit is stale and
does not satisfy a transition for a newer commit. Evidence payloads are opaque
JSON: Bitwing stores and returns them but branches only on kind and revision.
The idempotency key is the caller's stable identity for one logical move. A
retry with the same key returns the original occurrence without applying the
edge or its event again, including self-loop transitions. Each receipt records
the pinned workflow, named edge, source and destination, revision, actor, and
identity; `transition-occurrences` lists them in ledger order.

Ticket-workflow publication, transitions, occurrences, and evidence are CLI-only.
The dashboard API exposes the ticket state that results from those commands.

### Default lifecycle

`ticket status`, evidence, and contract commands operate on `ticket@1`.
Custom workflows advance through `ticket transition`.
Queue and dashboard placement, default-list terminality, and dependency wakeups
come from each pinned state's metadata, so consumers do not need to recognize
custom state names.
