import type { GroupNode, Ticket } from "./api.ts";

export type GroupListTicket = Pick<
  Ticket,
  | "id"
  | "title"
  | "priority"
  | "status"
  | "updated_at"
  | "last_activity_at"
  | "workflow_metadata"
  | "effective_snoozed_until"
  | "snoozed_by_group"
>;
export type GroupListNode = Omit<GroupNode, "tickets" | "groups"> & {
  tickets?: GroupListTicket[];
  groups?: GroupListNode[];
};

export function groupListProjection(groups: GroupNode[]): GroupListNode[] {
  return groups.map(({ tickets, groups: children, ...group }) => ({
    ...group,
    ...(tickets === undefined
      ? {}
      : {
          tickets: tickets.map(
            ({
              id,
              title,
              priority,
              status,
              updated_at,
              last_activity_at,
              workflow_metadata,
              effective_snoozed_until,
              snoozed_by_group,
            }) => ({
              id,
              title,
              priority,
              status,
              updated_at,
              ...(last_activity_at ? { last_activity_at } : {}),
              ...(workflow_metadata ? { workflow_metadata } : {}),
              ...(effective_snoozed_until ? { effective_snoozed_until } : {}),
              ...(snoozed_by_group ? { snoozed_by_group } : {}),
            }),
          ),
        }),
    ...(children === undefined
      ? {}
      : { groups: groupListProjection(children) }),
  }));
}

export const GROUP_FILTER_KEYS = [
  "show",
  "completion",
  "repo",
  "label",
  "q",
  "created",
  "updated",
  "sort",
  "snooze",
];
export const GROUP_SECTIONS = [
  "triage",
  "ready",
  "in_flight",
  "done",
  "cancelled",
] as const;

export function groupFilterQuery(raw: string): string {
  const source = new URLSearchParams(raw);
  const result = new URLSearchParams();
  for (const key of GROUP_FILTER_KEYS) {
    const value = source.get(key);
    if (value) result.set(key, value);
  }
  return result.toString();
}

export function flattenGroups(groups: GroupListNode[]): GroupListNode[] {
  return groups.flatMap((group) => [
    group,
    ...flattenGroups(group.groups ?? []),
  ]);
}

export function groupProgress(node: GroupListNode): {
  done: number;
  total: number;
} {
  const tickets = flattenGroups([node]).flatMap((group) => group.tickets ?? []);
  return {
    done: tickets.filter((ticket) =>
      ticket.workflow_metadata
        ? ticket.workflow_metadata.terminal
        : ["done", "cancelled"].includes(ticket.status),
    ).length,
    total: tickets.length,
  };
}

export function groupStatusValues(node: GroupListNode): string[] {
  return [node.status];
}

/**
 * Reports whether node or any group beneath it satisfies pred, so a filter
 * that names a subgroup still surfaces the tree it lives in.
 */
export function groupTreeMatches(
  node: GroupListNode,
  pred: (group: GroupListNode) => boolean,
): boolean {
  return (
    pred(node) ||
    (node.groups ?? []).some((child) => groupTreeMatches(child, pred))
  );
}

/** Sorts a forest and every level beneath it with one comparator. */
export function sortGroupTree(
  nodes: GroupListNode[],
  compare: (a: GroupListNode, b: GroupListNode) => number,
): GroupListNode[] {
  return [...nodes]
    .sort(compare)
    .map((node) =>
      node.groups === undefined
        ? node
        : { ...node, groups: sortGroupTree(node.groups, compare) },
    );
}
