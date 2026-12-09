# Chores and runs

Bitwing records recurring or event-driven obligations without turning every
inspection into a ticket. A chore is a standing, versioned contract; a run is
one executor's durable attempt. Findings, reports, and tickets remain separate
outcomes.

## The boundary

Bitwing owns definitions, due state, one-active-run arbitration, immutable run
snapshots, and terminal outcomes. Its narrow local scheduler boundary claims
one due contract per call, but it does not install a timer, start an agent,
create an environment, resolve private context, or apply a finding. A script, Claude, Codex, or another external executor consumes the
same JSON contract.

The executor receives a contract and decides how to do the work. Automatic
remediation is forbidden unless the definition explicitly sets
`remediation.allowed`; the default is inspect-and-report to the fingerprinted
findings ledger. Each scheduler claim represents one provider attempt. A
failed non-final attempt is released to Bitwing, which applies the snapshotted
backoff before admitting the next attempt. Bitwing accepts a terminal failure
only after the attempt budget is exhausted, and never advertises a retry while
advancing the chore's cadence.

## Contract

`bitwing chore add` accepts either `--every` for an interval or `--event` for
an opaque event name. Event chores do not appear in the time-based due list;
the external event delivery claims them directly.

```bash
bitwing chore add --name architecture-review \
  --executor claude --eligible-executor claude,codex \
  --every 1d --repo sparkwing --repo sample-api \
  --context repo:architecture --policy repo:AGENTS.md \
  --output-schema bitwing.findings --output-version 1 \
  --evidence report --result findings --dedup fingerprint \
  --promotion threshold --promote-after 3 \
  --retry-attempts 2 --retry-backoff 30m --claim-timeout 2h \
  --escalate-after 2 --escalate-to owner \
  --message "Review recent changes for architectural drift"
```

The versioned contract contains:

- typed interval or event schedule;
- repository and opaque context scope;
- eligible and preferred executor profiles;
- output schema, version, required evidence, and result destination;
- deduplication and finding-promotion policy;
- retry and escalation policy; and
- an explicit remediation permission, false by default.

Policy and context references remain opaque. Bitwing stores and snapshots them
but does not fetch or interpret them, so private standards do not leak into a
public repository.

## Claim and outcome delivery

```bash
export BITWING_HOLDER=reviewer-session-42
bitwing chore claim --name architecture-review -o json
bitwing chore outcome --run 17 -o json
# Copy the returned `envelope` object and fill its idempotency key,
# evidence values, and configured destination payload.
bitwing chore deliver --file outcome.json -o json
bitwing chore outcomes --run 17 -o json
```

The claim creates exactly one active run. Repeating it with the same holder
resumes that run; another holder is refused. Every definition field and the
complete versioned contract are copied into the run, so later edits cannot
rewrite history.

Terminal outcomes are `succeeded`, `failed`, and `could_not_run`. A failure or
could-not-run outcome requires a reason. `chore outcome` returns the run's
immutable schema, version, destination, evidence requirements, and an envelope
skeleton. The executor adds a unique `idempotency_key`, evidence values, and
the destination payload before delivering it. Keys are non-empty and at most
200 bytes.

Delivery validates against the contract copied into the run rather than the
current chore definition. It commits the terminal run and its configured
report, fingerprinted findings, explicitly structured ticket, or absence of an
artifact in one SQLite transaction. A ticket destination requires a `ticket`
object with at least a title; report text is never interpreted as a ticket.
Required evidence is typed but opaque JSON, so provider receipts and private
context can be recorded without teaching Bitwing about an executor.

For a scheduler claim, `chore outcome` pins the envelope to the scheduler's
durable attempt. Delivery settles that attempt, cadence, escalation fact, and
originating adapter heartbeat in the same transaction as the immutable
receipt. An exact replay returns the receipt without applying any of those
updates again.

Outcome history returns the accepted envelope beside its receipt, so the report,
finding batch, explicit ticket data, evidence, or deliberate lack of an artifact
remains inspectable as one committed delivery. An exact envelope replay returns
the original receipt with `replay: true` and
does not advance finding streaks or create another ticket. Reusing the run with
a changed key or body is rejected. Threshold/manual promotion, retry exhaustion,
escalation, and remediation permission appear as receipt facts only: this
boundary never promotes a finding, retries work, sends an escalation, or runs
remediation itself.

### Delivery clock, attempt clock, and outcome

A definition carries two clocks. `last_run` is the last delivery that actually
succeeded and is the only clock cadence is measured from. `last_attempt` is the
last attempt of any outcome and controls retry backoff. `last_outcome` is the
authoritative outcome of the newest settled attempt. Every surface reads that
outcome to decide whether a chore is failing; timestamps are never used to
order attempts because two completions may share a second and wall clocks can
move backwards.

A failed attempt therefore never buys a chore a quiet cadence. The obligation
stays owed, and the contract's `--retry-backoff` becomes the floor on how soon
a failing definition may be claimed again, so a broken executor stays visible
and retryable without being asked on every tick. When a definition exhausts its
attempts, or reaches an earlier configured escalation threshold, the escalation
appears in the ordinary `bitwing inbox` alongside ticket decisions and retires
itself as soon as the chore delivers again. Retryable attempts are described as
escalation due; only the final attempt is described as exhausted. Dashboard
dueness comes from this same server-side admission policy, including retry
backoff and active-run exclusion, rather than browser cadence arithmetic.

Databases written before the attempt clock existed stamped `last_run` on every
settled outcome, successful or not. On upgrade, both clocks are rebuilt from
the durable run history: `last_run` becomes the newest successful delivery
(empty when there has never been one), `last_attempt` the newest settled
completion time, and `last_outcome` the newest settled status by monotonic run
ID. A chore that had exhausted its attempts before the upgrade reads as failing
-- and is owed again after its retry backoff -- immediately, not after another
failed run. Only a definition with no recorded run history keeps its existing
`last_run` as both clocks and a successful outcome.

## Local scheduler boundary

`scheduler run` is the provider-neutral single-run interface for unattended
chores. Each call expires abandoned claims, returns at most one eligible retry,
queued event, or due interval definition, and emits the complete immutable run
contract as JSON. It never invokes the preferred executor.

Eligible interval work is ordered by its next-due instant, with never-run
definitions first. A frequently due definition therefore cannot starve an
older obligation merely because its name sorts earlier.

```bash
bitwing chore scheduler run --holder local-timer --adapter-id local-timer -o json
bitwing chore scheduler status -o json
```

Each returned claim includes its current attempt and absolute
`claim_expires_at`. An adapter invokes exactly one eligible provider once. If a
non-final attempt cannot produce a valid envelope, it releases that attempt:

```bash
bitwing chore scheduler fail --run 17 --holder local-timer \
  --reason "provider unavailable" -o json
```

The failure response includes the durable `retry_after`. A scheduler tick
before that instant does not retry; one at or after it may claim the next
attempt from the same immutable snapshot. Repeating the same failure is
idempotent. `scheduler fail` refuses the final attempt because only `chore
deliver` may terminally settle a contracted run.

Every caller identifies its adapter with `--adapter-id` and may set
`--stale-after` (15 minutes by default). Status returns every adapter separately
as `absent`, `healthy`, `stale`, or `could_not_run`; one healthy timer cannot
hide another timer's failure.

The definition's `--claim-timeout`, `--retry-attempts`, `--retry-backoff`,
`--escalate-after`, and `--escalate-to` values are snapshotted into the first
claim. An abandoned claim becomes `could_not_run`; an eligible retry keeps the
original prompt, scope, policies, and recovery facts even if the definition is
edited later. Expiry may mark escalation due, but the scheduler never performs
remediation.

Events use a caller-owned delivery key. Identity is the event name plus the
key, so independent event sources may reuse an opaque key. If the selected
handler already has an active run, Bitwing durably queues the delivery; a later
scheduler tick claims the oldest backlog entry before interval work.

```bash
bitwing chore scheduler event --event sentry.issue \
  --key "$WEBHOOK_DELIVERY_ID" --holder sentry-hook -o json
```

### Scheduling the caller

Bitwing installs no timer. The caller-owned executable calls `chore scheduler
run` itself, and whoever owns that executable also schedules it, for example
with a Sparkwing schedule declared in their own repository:

```yaml
pipelines:
  - name: chores
    entrypoint: Chores
    on:
      schedule:
        - cron: "*/5 * * * *"
          tz: local
          where: local
          overlap: skip
```

`sparkwing schedules install -C <checkout> --schedule chores` arms it on one
machine. The executable passes a stable `--adapter-id` and a `--stale-after`
longer than its cadence, so `chore scheduler status` reports a timer that
stopped firing as `stale`. When it cannot run a claimed contract, it records
that with `chore scheduler heartbeat --outcome could_not_run --reason <text>`.
Write the reason from controlled parts such as an exit status and a log path:
it is durable and shown to every reader, so never quote the executable's raw
output, which can carry a credential or a prompt.

## API

`bitwing chore` is the top-level contract surface. Enable and disable a
definition with `POST /api/work/chore-definitions/{name}/toggle`. The toggle
preserves its clocks and contract.

Run history shows the newest 50 summaries per page. Open a run to read its
snapshotted prompt, contract, report, failure reason and accepted outcome.
History links do not prefetch those full records. Newer runs, Older runs and
Latest runs navigate the complete history.

`bitwing chore runs --name <name>` has the same default. JSON emits one summary
per line followed by a `kind: summary` record with `total`, `page`, `pages`,
`limit` and `snapshot`. Continue with `--page` and the returned `--snapshot`.
`--limit` accepts 1 through 200. Plain output keeps the tab-separated run rows.
Read full snapshots with `bitwing chore outcome --run <id>` and delivered
evidence with `bitwing chore outcomes --run <id>`.

The run-list API returns `{runs, total, page, pages, limit, snapshot}`. It accepts
`chore`, `page`, `limit` and `snapshot`. Counts and rows share one database read.
The snapshot is an upper run ID, so new claims do not shift later pages.
Completions remain visible. Drop the snapshot for the latest runs. Pages past
the end resolve to the last page, and malformed or nonpositive bounds fail.

The API is `/api/work/chore-definitions` and `/api/work/chore-runs`.
`GET /api/work/chore-runs/summary` returns `total` and `running` (the sorted
names of chores with an active run). The overview uses this summary because
counts and active badges do not need stored prompts or reports.
`GET /api/work/chore-runs/{id}/outcome` discovers the envelope and
`POST /api/work/chore-runs/{id}/deliver` accepts it.
`GET /api/work/chore-outcomes` reads the delivered receipts back, newest
delivery first rather than newest run, since a retried run delivers after runs
created later; `?chore=<name>` narrows to one contract and `?run=<id>` reads one
delivery. The two selectors cannot be combined, and a run that has delivered
nothing yet answers 404. `?limit=<n>` bounds the read for a caller rendering
recent history; without it the whole history is returned, as `bitwing chore
outcomes` prints it. The dashboard's Chores page renders this history.

Scheduling and execution are deliberately separate seams. An external local
scheduler may claim a run and invoke a configured executor; atomic delivery is
their narrow settlement boundary. Bitwing validates and durably accepts the
result without spawning either one.
