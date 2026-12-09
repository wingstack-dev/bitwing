import { type QueueTicket } from "./api.ts";

export type QueueWorkflowGroups = {
  now: QueueTicket[];
  next: QueueTicket[];
  defaultNext: QueueTicket[];
  upNext: QueueTicket[];
  deferred: QueueTicket[];
  untriaged: QueueTicket[];
  triagedCount: number;
};

export function usesDefaultQueue(ticket: QueueTicket): boolean {
  return ticket.workflow_key === "ticket";
}

// groupQueueTickets keeps triage controls scoped to the default ticket workflow. A custom
// workflow's queue metadata is authoritative, so a metadata-next state belongs in
// Up next and must never be projected as untriaged or deferred work.
export function groupQueueTickets(tickets: QueueTicket[]): QueueWorkflowGroups {
  const now = tickets.filter(
    (ticket) => ticket.workflow_metadata?.queue === "now",
  );
  const next = tickets.filter(
    (ticket) => ticket.workflow_metadata?.queue === "next",
  );
  const defaultNext = next.filter(usesDefaultQueue);
  const deferred = defaultNext.filter(
    (ticket) => ticket.rank == null && Boolean(ticket.defer_reason),
  );
  const untriaged = defaultNext.filter(
    (ticket) => ticket.rank == null && !ticket.defer_reason,
  );
  return {
    now,
    next,
    defaultNext,
    upNext: next.filter(
      (ticket) => !usesDefaultQueue(ticket) || ticket.rank != null,
    ),
    deferred,
    untriaged,
    triagedCount: defaultNext.filter(
      (ticket) => ticket.rank != null || Boolean(ticket.defer_reason),
    ).length,
  };
}
