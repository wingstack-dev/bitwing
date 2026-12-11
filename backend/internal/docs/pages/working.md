# Working with Bitwing

Bitwing records durable work facts. It does not require every code change to
become a ticket or force one development workflow. A human normally works with
one lead agent, and that lead chooses the lightest path that preserves the
needed context and confidence.

## Choose a work shape

Small, understood work can happen in the current checkout or a plain branch.
The conversation and Git history may be enough of a record. Run the smallest
useful checks and land it when the evidence matches the risk.

Create a ticket when the work needs to be parked, resumed, coordinated, grouped,
or held to an explicit delivery contract:

```sh
bitwing ticket create -t "Add CSV export" -p P2 -r bitwing
```

Only the title is required. Repository, labels, effort, body, due date, and
groups are optional. A ticket names nobody to dispatch it and fixes no merge
lifecycle. `ticket list`, `ticket queue`, and `search` expose the durable
backlog without deciding who must implement it.

## Browse tickets

The Tasks dashboard shows 50 matching tickets per page. Search covers titles,
full ticket bodies, identifiers, repositories, and labels before the page is
selected. Facet counts describe the full source set, including closed tickets.
Today uses your browser's local day. Filters and page links stay in the URL. Changing a filter returns to page one;
an out-of-range page link shows the last available page. Grouped pages keep
group order and show each group's full matching count beside its visible rows.
The API selects and hydrates only the visible summaries. Page links retain an
upper ticket ID, so new tickets do not shift an existing traversal. Changing a
filter starts a fresh traversal. Edits to existing tickets remain visible.
Custom workflow terminal states determine which tickets the default view hides.

The Findings dashboard loads 50 results at a time. Load more findings continues
through the filtered results. Search and facet totals cover the full ledger,
including findings outside the loaded window. Groups retain nested membership,
progress, and expansion while loading only the ticket fields shown in the list.

## Status and turn

A status says where the work rests: `triage`, `ready`, `in_flight`, `done`,
`cancelled`. Reviewing, testing, documenting, merging, and releasing are not
statuses. They interleave -- a change is tested before and after review -- so
they are delivery contract stages, which impose no order.

`ticket status -s cancelled` requires `--reason "<why>"`. The ticket carries it
as `cancel_reason` and `ticket show` prints it, so a backlog sweep leaves a
record a later reader can act on. Reopening clears it. The dashboard's status
control and the HTTP API accept a cancel without one.

A turn says who is expected to act next, and there are only two parties:

- `agent` -- the agent's move, whatever activity that involves;
- `owner` -- your move, because something here needs a person;
- empty -- neither, because an open dependency blocks it or the work is finished.

Status and turn are orthogonal: any status may carry any turn. The turn is stored
rather than derived, so one field answers "whose move is it" without walking the
gates, and it is what `--turn` filters on:

```sh
bitwing ticket list --turn owner
bitwing ticket list --turn agent -s in_flight
```

There are no assignees and no assigned reviewer. A review is a contract stage
satisfied by evidence that a review happened, not a seat somebody occupies. Where
a repository genuinely needs more states, publish a custom workflow.

## Lead the work

The lead agent owns the working plan and may delegate with native Claude or
Codex subagents. It chooses among:

- the current checkout, a plain Git branch, or an isolated Xwing session;
- a ticket-backed, group-backed, or ticketless environment;
- focused tests, broader checks, or a documented waiver;
- self-review or an independent reviewer;
- direct landing or an explicit branch merge.

## Isolation and coordination

Use Xwing directly when isolation or a resumable multi-repository environment
helps. Nothing about isolation is implied by ticket status.

## Prove and decide

Repositories own their build and test commands. Sparkwing can execute and cache
those checks, but the lead selects evidence according to the change. A narrow
documentation edit should not pay the same tax as a schema migration or release
candidate.

A delivery contract is how those decisions are recorded. Moving a ticket to
`in_flight` snapshots the matching profile for its repository and each active
delivery. Finish the useful stages, waive them, or mark them not applicable with
a reason. One explicit delivery decision per pinned repository is the only
contract completion gate:

```sh
bitwing ticket status -i BW-n -s in_flight
bitwing ticket contract show -i BW-n
```

Use `ticket contract opt-out -i BW-n -r <repo> --reason <why>` when a profile
does not fit. `contract pin` clears that opt-out and restores the immutable pin,
so it remains available as a repair path.

Review, test, and integration decisions belong to delivery contracts, which
carry a disposition and a reason.

An independent reviewer is valuable for risky, subtle, or release-boundary
work. The lead may waive it for low-risk work and record that decision in the
delivery contract.

## Record the outcome

Ticket comments, reports, delivery records, and the timeline preserve what
happened. A lead can merge or release without routing the operation through
Bitwing.

`ticket record-landings` reads a repository's branch and records each commit as
evidence on every ticket its subject or `Tickets:` trailer names, moving triage
tickets to `in_flight`. It remembers how far it read, so a hook or schedule can
run it after every landing without recording anything twice. It never closes a
ticket:

```sh
bitwing ticket record-landings --repo ~/code/bitwing
```

Close a P2 or P3 ticket that has recorded evidence and owes no required delivery
stage with one sentence. Everything else, and anything that left work undone or
a decision to explain, takes the full closing report:

```sh
bitwing ticket status -i BW-n -s done --summary "Fixed the typo in the status help."
bitwing ticket report --scaffold -o plain > report.md
bitwing ticket status -i BW-n -s done --report-file report.md
```

For multi-repository changes, one ticket may name every affected repository and
one Xwing session may contain them. Bitwing delivery declarations
are useful when the ledger must prove each repository landed; otherwise ordinary
Git plus a closing report is sufficient.

## Group related work

Groups are lightweight organization. They can represent a theme, initiative,
release candidate, or a convenient shared Xwing session across several tickets.
Membership does not imply that every group must release or that every ticket
must share a branch.

Create a group, add independent tickets, and use the tree as shared context.
Whether those tickets share an environment or release is a lead-agent decision,
not a property Bitwing infers from membership.

There are no sub-tickets. Tickets stay independent work records; groups provide
nestable context without turning a parent and child into competing work units.

A group's repository is a label, not a boundary. A child group or a member
ticket may name a different repository, which is what a cross-tool process group
needs. A new child inherits its parent's repository when `--repo` is omitted;
`bitwing group edit -g G-2 -r ""` clears it.

`bitwing group tree` names each member ticket with its id, title and status and
leaves the body out; read one with `bitwing ticket show`. `bitwing ticket list -g
G-2` covers the group and every group beneath it, so a parent whose work sits in
its children still lists that work.

Set a group's status with `bitwing group status -g G-2 -s done`. Groups use
triage, ready, in_flight, done, and cancelled. New groups start in triage;
existing open groups migrate to triage. Status changes are manual and preserve
tickets and nested groups. Completion is a separate derived indicator: a group
can be in flight with every member complete, or done with unfinished members.
Groups accept members and children in every status. To resume a group, set its
status to ready or in_flight. The former destructive `group cancel` command is
replaced by `group status -s cancelled`, which preserves membership.

The Groups view separates these statuses into collapsible sections. Done and
Cancelled start collapsed. Section choices and filters are remembered in the
browser. Search, repository, label, and status filters narrow the groups.
The group editor saves title, description, repository, and labels together.
`PATCH /api/work/groups/G-2` accepts those fields plus `status` in one atomic edit.
The groups list includes all statuses.

Create a group from the New group control in the groups toolbar, from the empty
state when no group exists, or from New child group on a group's own page, which
seeds the parent. `POST /api/work/groups` takes the fields `group create` takes:
`title` is required, and `description`, `repo`, `parent` and `labels` are
optional. A group with a parent inherits the parent's repository when `repo` is
absent. Cancel a group from the status control on either the list or the group's
page; cancelling preserves its tickets and children.

## Snooze until a date

Snooze means do not surface this work before a date. It is independent of the due
date, which remains a deadline, and the indefinite defer reason.

```sh
bitwing ticket snooze -i BW-n --until <date>
bitwing ticket wake -i BW-n
bitwing group snooze -g G-n --until <date>
bitwing group wake -g G-n
bitwing ticket list --snooze snoozed
bitwing group tree --snooze all
```

Plain dates resolve to midnight in the caller's local timezone; an explicit
RFC3339 timestamp identifies an exact instant. The dashboard uses the browser's
local date. A direct snooze moves built-in tickets and groups to triage now,
then excludes them from active lists, queue and attention until that instant.
They reappear naturally without a scheduler changing their records. Custom
workflows retain their pinned state and must already be nonterminal with no
queue section; move through their legal transitions before snoozing otherwise.

A group's snooze also quiets its descendants without changing their statuses or
individual dates. The latest future date wins. Waking a record clears only its
own date; a later ancestor date still applies. Explicit status changes clear an
own snooze, while edits to titles, descriptions, labels and due dates retain it.

The listing filter `--snooze active|all|snoozed` defaults to active and applies
before counts and paging. `--all` still controls terminal-state inclusion and
does not override snooze. Explicit detail and group membership views always
retain snoozed work; `group tree --group` cannot combine with a root snooze filter.
Exports and explicit search also retain snoozed records. Snoozed tickets remain
unfinished blockers and still contribute to group completion.

The dashboard has date and Wake controls on ticket/group details, alarm-clock
badges with effective wake dates inside groups, and separate home triage panels
for tickets and groups. Open the controlling ancestor when an inherited date
keeps a ticket quiet after its own date has been cleared.

Expanded group ticket rows show relative last-activity times, with exact times
on hover. Activity includes ticket edits, comments, and recorded events. Group ticket
responses expose this as `last_activity_at`. Home's
snoozed ticket and group dropdowns expand inline to show wake dates; a larger
result set links to its full listing. Snooze badges use an outline clock icon.

## Dated obligations

A dated obligation, such as a credential rotation, is a ticket that stays quiet
until shortly before its deadline. Snooze it until the date to start the work,
set the deadline as its due date, and label it `credential-rotation` or a
similar category:

```sh
bitwing ticket create -t "Rotate the deploy key" --due 2027-03-01 -l credential-rotation
bitwing ticket snooze -i BW-n --until 2027-02-22
```

`bitwing inbox` shows an open, unsnoozed ticket as a `due` row once it is
overdue or due within 7 days, the same set `bitwing ticket list --due-within 7`
lists. `bitwing info` then leads its next steps with that listing. Finishing the
ticket, snoozing it, or moving its due date more than 7 days out clears the row. For a recurring
obligation, make the procedure's last step create the next ticket, snoozed and
due.

## Ticket workspace

The dashboard has separate Tickets, Groups, and Queue entries in the sidebar.
Their lists stay within a centered reading width on large screens, and collapsed
group rows stay compact.
Click a ticket to open its editor on the right. The list narrows to ticket keys,
titles, priority, status, and turn where available. Click the selected ticket
again, press Escape, or use Close to restore the full list. On narrow screens,
details fill the workspace until closed.

Use j/k or the up/down arrows to select adjacent visible tickets, Enter to
toggle the selected ticket, and h/l or the left/right arrows to focus the list
or details. Tab and Shift-Tab move through links and editor controls. Shortcuts
leave typing fields and open dialogs alone. Press ? for keyboard help.

The URL keeps the selected ticket and each page's filters. Browser Back and Forward
restore that context. Modified clicks open ticket links in another tab. The
Tickets keeps its paged search; Groups keeps its nested collections; Queue
keeps the ledger's work order and defer controls.
