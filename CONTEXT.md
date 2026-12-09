# Work ledger

Bitwing records work to review and procedures to carry out. A procedure does not
become a collection of work tickets merely because it has several steps.

## Language

**Group**:
A named collection of related work the human wants to review. Its status is a
manual decision, independent of its members' completion.
_Avoid_: Release checklist, workflow run

**Completed group**:
A group whose descendant tickets are all terminal. Completed describes progress;
done records the human or agent's decision that the group is finished.
_Avoid_: Automatically done

**Done group**:
A group accepted as finished, normally with all descendant tickets terminal.
Unfinished descendants are a rare, explicitly justified exception.

**Workflow**:
A named, reusable checklist describing a repeatable procedure. Each published
version fixes the instructions and required steps for runs that use it.
_Avoid_: Group of procedure tickets

**Workflow run**:
One attempt to carry out a workflow, with its own checklist, context, evidence,
and outcome. It keeps the workflow version it started with.
_Avoid_: Release group, lane tickets

**Step**:
One instruction in a workflow checklist. A required step needs completion
evidence before the run can be marked done.
_Avoid_: Ticket, subtask

**Ticket workflow**:
The states and legal transitions governing a work ticket's lifecycle.
_Avoid_: Checklist workflow

**Snooze**:
A date before which work stays out of active views. Direct snooze puts built-in work in
triage for its return; it does not change a due date or complete the work.
_Avoid_: Due date, indefinite deferral

**Effective snooze**:
The latest future snooze date on a record or its ancestor groups. An ancestor
can quiet a collection without changing its members' statuses or own dates.
_Avoid_: Copied snooze label
