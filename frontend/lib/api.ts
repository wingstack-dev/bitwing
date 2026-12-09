import type { SnoozeRecord, SnoozeFilterValue } from "./snooze.ts";
import type { TaskPage } from "./taskPage.ts";
export type Ticket = SnoozeRecord & {
  id: string;
  title: string;
  body?: string;
  status: string;
  workflow_key?: string;
  workflow_version?: number;
  workflow_state?: string;
  workflow_metadata?: WorkflowStateMetadata;
  priority: string;
  effort?: string;
  repo?: string;
  labels?: string[];
  group?: string;
  rank?: number;
  defer_reason?: string;
  due_at?: string;
  acknowledged_at?: string;
  blocked_by?: string[];
  duplicate_of?: string;
  duplicates?: string[];
  /** "agent", "owner" (the human), or absent when the ticket is blocked or terminal. */
  turn?: string;
  /** What the ticket waits on from a human; empty when nothing is awaited. */
  awaiting?: AwaitingHuman[];
  created_at: string;
  updated_at: string;
  last_activity_at?: string;
};

export type WorkflowStateMetadata = {
  name: string;
  label: string;
  order: number;
  terminal?: boolean;
  queue?: "now" | "next";
  turn?: string;
};

export type LinkRef = { id: string; title: string; status: string };

export type TicketLinks = {
  blocks?: LinkRef[];
  blockers?: LinkRef[];
  relates?: LinkRef[];
  /** Consumer-owned namespaced facts. bitwing never interprets them, so the UI
   * must not branch on a value: render a namespace as a link when it carries
   * url and label, as data otherwise. */
  ext?: Record<string, unknown>;
};

export type ExtLink = { namespace: string; url: string; label: string };

export function extLinks(ext: Record<string, unknown> | undefined): ExtLink[] {
  if (!ext) return [];
  const out: ExtLink[] = [];
  for (const namespace of Object.keys(ext).sort()) {
    const v = ext[namespace];
    if (typeof v !== "object" || v === null) continue;
    const { url, label } = v as { url?: unknown; label?: unknown };
    if (typeof url !== "string" || typeof label !== "string") continue;
    if (!safeExtLinkUrl(url) || !label) continue;
    out.push({ namespace, url, label });
  }
  return out;
}

function safeExtLinkUrl(raw: string): boolean {
  try {
    const url = new URL(raw);
    return url.protocol === "http:" || url.protocol === "https:";
  } catch {
    return false;
  }
}

// In the browser, calls go same-origin so Next's proxy sidesteps CORS; on the
// server, fetch requires an absolute URL.
export const BASE_URL =
  typeof window === "undefined"
    ? (process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:3201")
    : "";

// Server-only: the same-origin proxy injects the header server-side so the
// token never ships to the browser.
function bearerToken(): string | undefined {
  if (typeof window !== "undefined") return undefined;
  return process.env.BITWING_API_TOKEN || undefined;
}

export async function apiFetch(
  url: string,
  init: RequestInit = {},
): Promise<Response> {
  const token = bearerToken();
  if (!token) return fetch(url, init);
  const headers = new Headers(init.headers);
  headers.set("Authorization", `Bearer ${token}`);
  return fetch(url, { ...init, headers });
}

export type Comment = {
  id: number;
  ticket: string;
  author: string;
  body: string;
  created_at: string;
};

export type GroupNode = SnoozeRecord & {
  id: string;
  parent?: string;
  title: string;
  description?: string;
  status: string;
  repo?: string;
  labels?: string[];
  /** complete is derived from the group's tickets and children, never stored. */
  complete?: boolean;
  created_at: string;
  updated_at: string;
  tickets?: Ticket[];
  groups?: GroupNode[];
};

/** Root groups matching snooze visibility; explicit detail reads retain all members. */
export async function getGroups(
  snooze: SnoozeFilterValue = "active",
): Promise<GroupNode[]> {
  const res = await apiFetch(`${BASE_URL}/api/work/groups?snooze=${snooze}`, {
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`failed to load groups (${res.status})`);
  return (await res.json()) ?? [];
}

export async function getGroup(key: string): Promise<GroupNode | null> {
  const res = await apiFetch(
    `${BASE_URL}/api/work/groups/${encodeURIComponent(key)}`,
    { cache: "no-store" },
  );
  if (!res.ok) return null;
  return res.json();
}

export type GroupMeta = {
  key: string;
  title: string;
  status: string;
};

export function flattenGroupMeta(
  roots: GroupNode[],
): Record<string, GroupMeta> {
  const out: Record<string, GroupMeta> = {};
  const walk = (node: GroupNode) => {
    out[node.id] = {
      key: node.id,
      title: node.title,
      status: node.status,
    };
    for (const child of node.groups ?? []) walk(child);
  };
  for (const r of roots) walk(r);
  return out;
}

export type Revision = {
  id: number;
  entity: string;
  entity_key: string;
  field: string;
  value: string;
  created_at: string;
};

/** Prior field values, newest first. */
export async function getTicketRevisions(key: string): Promise<Revision[]> {
  const res = await apiFetch(`${BASE_URL}/api/work/tickets/${key}/revisions`, {
    cache: "no-store",
  });
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export type WorkSummary = {
  counts: Record<string, number>;
  open: number;
  open_by_priority: Record<string, number>;
  done_last_7d: number;
  created_last_7d: number;
  urgent: Ticket[];
  recent_done: Ticket[];
};

export async function getWorkSummary(): Promise<WorkSummary | null> {
  const res = await apiFetch(`${BASE_URL}/api/work/summary`, {
    cache: "no-store",
  });
  if (!res.ok) return null;
  return res.json();
}

export type Escalation = {
  id: number;
  ticket: string;
  question: string;
  raised_by: string;
  status: string;
  resolution?: string;
  resolved_by?: string;
  created_at: string;
  resolved_at?: string;
};

export type AwaitKind = "decision" | "due" | "stalled" | "ack";

export type AttentionItem = {
  kind: AwaitKind;
  ticket?: string;
  /** Exactly one of ticket, chore, and run is set. */
  chore?: string;
  /** Workflow run key (WR-n) on a stalled row. */
  run?: string;
  subject?: string;
  since: string;
  by?: string;
  detail?: string;
  /** Prose statement of what resolving the row actually does. */
  commits?: string;
  action: string;
};

/** hidden_acks counts ack rows the default view suppressed; fetch with
 * all=true to include them. */
export type NeedsHumanInbox = {
  items: AttentionItem[];
  hidden_acks?: number;
};

export type AwaitingHuman = {
  kind: AwaitKind;
  since: string;
  by?: string;
  detail?: string;
  commits?: string;
  action: string;
};

export async function getNeedsHumanInbox(
  all = false,
): Promise<NeedsHumanInbox | null> {
  const url = all
    ? `${BASE_URL}/api/work/inbox?all=true`
    : `${BASE_URL}/api/work/inbox`;
  const res = await apiFetch(url, {
    cache: "no-store",
  });
  if (!res.ok) return null;
  return res.json();
}

export async function getTicket(
  key: string,
): Promise<(Ticket & { comments?: Comment[] } & TicketLinks) | null> {
  const res = await apiFetch(`${BASE_URL}/api/work/tickets/${key}`, {
    cache: "no-store",
  });
  if (!res.ok) return null;
  return res.json();
}

export type TicketEvent = {
  id: number;
  ticket: string;
  kind: string;
  from?: string;
  to?: string;
  actor?: string;
  authorized_by?: string;
  created_at: string;
};

/** Exactly one payload is set, matched by kind. */
export type TimelineEntry = {
  kind: "event" | "comment" | "finding" | "activity" | "delivery_stage";
  phase?: string;
  at: string;
  actor?: string;
  event?: TicketEvent;
  comment?: Comment;
  finding?: Finding;
  activity?: Activity;
  delivery_stage?: DeliveryStageRun;
};

/** Lifecycle events, comments, findings, activity and delivery evidence, oldest first. */
export async function getTicketTimeline(key: string): Promise<TimelineEntry[]> {
  const res = await apiFetch(`${BASE_URL}/api/work/tickets/${key}/timeline`, {
    cache: "no-store",
  });
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export function ticketPageQuery(params: URLSearchParams): string {
  const query = new URLSearchParams();
  for (const key of [
    "status",
    "priority",
    "effort",
    "turn",
    "group",
    "repo",
    "label",
    "ack",
    "q",
    "closed",
    "groupby",
    "overdue",
    "escalated",
    "created",
    "updated",
    "day_start",
    "page",
    "limit",
    "snapshot",
    "snooze",
  ])
    if (params.has(key)) query.set(key, params.get(key)!);
  return query.size ? `?${query}` : "";
}

export async function getTicketPage(
  params: URLSearchParams,
): Promise<TaskPage> {
  const res = await apiFetch(
    `${BASE_URL}/api/work/tickets${ticketPageQuery(params)}`,
    { cache: "no-store" },
  );
  if (!res.ok) throw new Error(`failed to load tickets (${res.status})`);
  return await res.json();
}

export type QueueTicket = Ticket;

export async function getQueue(): Promise<QueueTicket[]> {
  const res = await apiFetch(`${BASE_URL}/api/work/queue`, {
    cache: "no-store",
  });
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export type Finding = {
  id: number;
  fingerprint: string;
  source: string;
  kind: string;
  severity: string;
  title: string;
  detail?: string;
  status: string;
  repo?: string;
  actor?: string;
  linked_ticket?: string;
  labels?: string[];
  ticket?: string;
  dismiss_reason?: string;
  /** Consecutive runs that reported this finding; zero once one does not. */
  streak: number;
  /** Every run that ever reported it; never drops. */
  breaches: number;
  first_seen: string;
  last_seen: string;
};

export type FindingFilter = {
  source?: string;
  kind?: string;
  label?: string;
  repo?: string;
  severity?: string;
  status?: string;
  ticket?: string;
  q?: string;
  all?: boolean;
  sustained?: boolean;
  limit?: number;
  offset?: number;
  afterSeverity?: string;
  afterID?: number;
};

export type FindingFacetCount = { value: string; count: number };
export type FindingFacets = Record<string, FindingFacetCount[] | null>;

/** Mirrors the two promotion doors the server enforces. */
export const SUSTAIN_RUNS = 3;
export const BREACH_BUDGET = 10;

export function hasEarnedTicket(f: Finding): boolean {
  return f.streak >= SUSTAIN_RUNS || f.breaches >= BREACH_BUDGET;
}

/** Most severe first; resolved and wont_fix are hidden unless a matching
 * status filter or all is set. */
export async function getFindings(f: FindingFilter = {}): Promise<Finding[]> {
  const qs = new URLSearchParams();
  if (f.source) qs.set("source", f.source);
  if (f.kind) qs.set("kind", f.kind);
  if (f.label) qs.set("label", f.label);
  if (f.repo) qs.set("repo", f.repo);
  if (f.severity) qs.set("severity", f.severity);
  if (f.status) qs.set("status", f.status);
  if (f.ticket) qs.set("ticket", f.ticket);
  if (f.q) qs.set("q", f.q);
  if (f.all) qs.set("all", "1");
  if (f.sustained) qs.set("sustained", "1");
  if (f.limit) qs.set("limit", String(f.limit));
  if (f.offset) qs.set("offset", String(f.offset));
  if (f.afterSeverity) qs.set("after_severity", f.afterSeverity);
  if (f.afterID) qs.set("after_id", String(f.afterID));
  const suffix = qs.toString() ? `?${qs}` : "";
  const res = await apiFetch(`${BASE_URL}/api/work/findings${suffix}`, {
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`failed to load findings (${res.status})`);
  return (await res.json()) ?? [];
}

export async function getOwnerActor(): Promise<string> {
  const res = await apiFetch(`${BASE_URL}/api/dashboard/settings`, {
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`Could not load dashboard settings (${res.status}).`);
  const { owner_actor } = (await res.json()) as { owner_actor: string };
  return owner_actor;
}

export async function getFindingFacets(): Promise<FindingFacets> {
  const res = await apiFetch(`${BASE_URL}/api/work/findings/facets`, {
    cache: "no-store",
  });
  if (!res.ok) return {};
  return (await res.json()) ?? {};
}

export type CheckSource = {
  source: string;
  /** "passed", "failed" or "could not run" -- what the last run reported. */
  outcome: string;
  reason?: string;
  last_run_at: string;
  runs: number;
  /** Consecutive runs that could not run at all. Above zero means blind. */
  blind_runs: number;
  open_findings: number;
};

export async function getCheckSources(): Promise<CheckSource[]> {
  const res = await apiFetch(`${BASE_URL}/api/work/checks`, {
    cache: "no-store",
  });
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export type ChoreContract = {
  version: number;
  schedule: { kind: "interval" | "event"; expression: string };
  scope: { repositories: string[]; context_refs: string[] };
  executor: { eligible: string[]; preferred: string };
  output: {
    schema: string;
    version: number;
    required_evidence: string[];
    destination: "findings" | "report" | "ticket" | "none";
  };
  dedup: { strategy: "fingerprint" | "none"; scope: string };
  promotion: { mode: "manual" | "threshold" | "never"; threshold: number };
  retry: { max_attempts: number; backoff: string };
  escalation: { after_attempts: number; audience: string };
  remediation: { allowed: boolean };
};

export type Chore = {
  name: string;
  prompt: string;
  executor: string;
  cadence: string;
  policy_refs?: string[];
  contract: ChoreContract;
  enabled: boolean;
  /** The last delivery that succeeded, never merely attempted. */
  last_run?: string;
  last_attempt?: string;
  last_outcome?: "succeeded" | "failed" | "could_not_run";
};

export type ChoreRun = {
  id: number;
  chore: string;
  status: "running" | "succeeded" | "failed" | "could_not_run";
  holder: string;
  executor: string;
  cadence: string;
  previous_run?: string;
  prompt: string;
  policy_refs?: string[];
  contract: ChoreContract;
  report?: string;
  reason?: string;
  started_at: string;
  completed_at?: string;
};

export async function getChores(due = false): Promise<Chore[]> {
  const suffix = due ? "?due=1" : "";
  const res = await apiFetch(
    `${BASE_URL}/api/work/chore-definitions${suffix}`,
    {
      cache: "no-store",
    },
  );
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export async function getChore(name: string): Promise<Chore | null> {
  const res = await apiFetch(
    `${BASE_URL}/api/work/chore-definitions/${encodeURIComponent(name)}`,
    { cache: "no-store" },
  );
  if (!res.ok) return null;
  return res.json();
}

export async function getChoreRunSummary(): Promise<{
  total: number;
  running: string[];
}> {
  const res = await apiFetch(`${BASE_URL}/api/work/chore-runs/summary`, {
    cache: "no-store",
  });
  if (!res.ok) return { total: 0, running: [] };
  return res.json();
}

export type ChoreRunListItem = Pick<
  ChoreRun,
  "id" | "chore" | "status" | "holder" | "started_at" | "completed_at"
> & { schedule: ChoreContract["schedule"] };
export type ChoreRunPage = {
  runs: ChoreRunListItem[];
  total: number;
  page: number;
  pages: number;
  limit: number;
  snapshot: number;
};

export async function getChoreRunPage(
  name: string,
  page = "1",
  snapshot?: string,
): Promise<ChoreRunPage> {
  const query = new URLSearchParams({ chore: name, page });
  if (snapshot) query.set("snapshot", snapshot);
  const res = await apiFetch(`${BASE_URL}/api/work/chore-runs?${query}`, {
    cache: "no-store",
  });
  if (!res.ok) throw new Error(`failed to load chore runs (${res.status})`);
  return res.json();
}

export async function getChoreRun(id: number): Promise<ChoreRun | null> {
  const res = await apiFetch(`${BASE_URL}/api/work/chore-runs/${id}/outcome`, {
    cache: "no-store",
  });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`failed to load chore run (${res.status})`);
  return (await res.json()).run;
}

export type ChoreOutcomeReceipt = {
  version: number;
  run_id: number;
  chore: string;
  idempotency_key: string;
  schema: string;
  schema_version: number;
  destination: string;
  outcome: string;
  evidence_kinds?: string[];
  ticket?: string;
  remediation_allowed: boolean;
  remediation_executed: boolean;
  delivered_at: string;
  replay: boolean;
};

export type ChoreOutcome = {
  envelope: {
    run_id: number;
    outcome: string;
    reason?: string;
    report?: string;
  };
  receipt: ChoreOutcomeReceipt;
};

/** Newest delivery first. chore and run are mutually exclusive. */
export async function getChoreOutcomes(
  f: { chore?: string; run?: number; limit?: number } = {},
): Promise<ChoreOutcome[]> {
  const qs = new URLSearchParams();
  if (f.run) qs.set("run", String(f.run));
  else if (f.chore) qs.set("chore", f.chore);
  if (f.limit) qs.set("limit", String(f.limit));
  const suffix = qs.toString() ? `?${qs}` : "";
  const res = await apiFetch(`${BASE_URL}/api/work/chore-outcomes${suffix}`, {
    cache: "no-store",
  });
  if (res.status === 404) return [];
  if (!res.ok) throw new Error(`failed to load chore outcomes (${res.status})`);
  return (await res.json()) ?? [];
}

export type Activity = {
  id: string;
  message: string;
  kind: string;
  actor?: string;
  ticket?: string;
  group?: string;
  commit?: string;
  standard?: string;
  created_at: string;
};

export type ActivityEntry = {
  source: "activity" | "event";
  kind: string;
  at: string;
  actor?: string;
  ticket?: string;
  activity?: Activity;
  event?: TicketEvent;
};

export type ActivityFilter = {
  kind?: string;
  actor?: string;
  ticket?: string;
  q?: string;
  since?: string;
  limit?: number;
};

/** Newest first: one-off logged actions interleaved with ticket lifecycle milestones. */
export async function getActivityLog(
  f: ActivityFilter = {},
): Promise<ActivityEntry[]> {
  const qs = new URLSearchParams();
  if (f.kind) qs.set("kind", f.kind);
  if (f.actor) qs.set("actor", f.actor);
  if (f.ticket) qs.set("ticket", f.ticket);
  if (f.q) qs.set("q", f.q);
  if (f.since) qs.set("since", f.since);
  if (f.limit) qs.set("limit", String(f.limit));
  const suffix = qs.toString() ? `?${qs}` : "";
  const res = await apiFetch(`${BASE_URL}/api/work/activity${suffix}`, {
    cache: "no-store",
  });
  if (!res.ok) return [];
  return (await res.json()) ?? [];
}

export type DeliveryPolicyReference = {
  ref: string;
  visibility?: "public" | "private";
};

export type DeliveryStageDefinition = {
  key: string;
  title?: string;
  required?: boolean;
  actor_profile?: string;
  prompt?: string;
  policy_refs?: DeliveryPolicyReference[];
  evidence_kinds?: string[];
};

export type DeliveryProfilePin = {
  ticket: string;
  repository: string;
  profile_key: string;
  profile_version: number;
  definition: {
    key: string;
    version: number;
    title?: string;
    stages: DeliveryStageDefinition[];
  };
  pinned_at: string;
};

export type DeliveryStageRun = {
  id: number;
  ticket: string;
  repository: string;
  stage: string;
  attempt: number;
  holder: string;
  started_at: string;
  completed_at?: string;
  outcome?: "success" | "failed" | "waived" | "not_applicable";
  reason?: string;
  revision?: string;
  release_id?: string;
  duration_ms: number;
};

export type DeliveryProfileOptOut = {
  ticket: string;
  repository: string;
  reason: string;
  actor?: string;
  decided_at: string;
};

export type TicketDeliveryContract = {
  ticket: string;
  pins: DeliveryProfilePin[];
  opt_outs?: DeliveryProfileOptOut[];
  obligations: Array<{
    repository: string;
    profile_key: string;
    profile_version: number;
    stage: DeliveryStageDefinition;
    satisfied: boolean;
    disposition?: string;
    run_id?: number;
  }>;
  runs: DeliveryStageRun[];
  missing?: string[];
  stage_durations: Array<{ key: string; duration_ms: number }>;
  actor_durations: Array<{ key: string; duration_ms: number }>;
};

export type TicketReport = {
  ticket: string;
  sections: Record<string, string>;
  created_at?: string;
  updated_at?: string;
};

/** Canonical order; sections outside it sort after, alphabetically. */
export const REPORT_SECTION_ORDER = [
  "Summary",
  "Done",
  "Not done",
  "Follow-ups",
  "Decisions and tradeoffs",
  "Outbound Communications",
  "Unit",
  "Manual",
];

export function orderedReportSections(
  sections: Record<string, string>,
): Array<[string, string]> {
  const rank = (h: string) => {
    const i = REPORT_SECTION_ORDER.indexOf(h);
    return i === -1 ? REPORT_SECTION_ORDER.length : i;
  };
  return Object.keys(sections)
    .filter((h) => (sections[h] ?? "").trim() !== "")
    .sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
    .map((h) => [h, sections[h]]);
}

export async function getTicketReport(
  key: string,
): Promise<TicketReport | null> {
  try {
    const res = await apiFetch(
      `${BASE_URL}/api/work/tickets/${encodeURIComponent(key)}/report`,
      { cache: "no-store" },
    );
    if (!res.ok) return null;
    return res.json();
  } catch {
    return null;
  }
}

export type BriefSegment = {
  label: string;
  entries: ActivityEntry[];
};

export type Brief = {
  now: string;
  segments: BriefSegment[];
};

export async function getBrief(limit?: number): Promise<Brief | null> {
  try {
    const suffix = limit ? `?limit=${limit}` : "";
    const res = await apiFetch(`${BASE_URL}/api/work/brief${suffix}`, {
      cache: "no-store",
    });
    if (!res.ok) return null;
    return res.json();
  } catch {
    return null;
  }
}

/** Rows an acknowledge-all would clear. Decisions and chore rows are never
 * bulk-resolved. */
export function ackableCount(inbox: NeedsHumanInbox): number {
  return inbox.items.filter((i) => i.kind === "ack" && !!i.ticket).length;
}

export async function getTicketDeliveryContract(
  key: string,
): Promise<TicketDeliveryContract | null> {
  const res = await apiFetch(
    `${BASE_URL}/api/work/tickets/${encodeURIComponent(key)}/delivery-contract`,
    { cache: "no-store" },
  );
  if (!res.ok) return null;
  return res.json();
}
