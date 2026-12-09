import assert from "node:assert/strict";
import test from "node:test";
import type { GroupNode, Ticket } from "./api.ts";
import {
  groupListProjection,
  groupTreeMatches,
  sortGroupTree,
  type GroupListNode,
} from "./groupList.ts";

test("group browsing retains nested membership and progress without ticket bodies", () => {
  const ticket = {
    id: "BW-1",
    title: "Review",
    priority: "P2",
    status: "done",
    updated_at: "2026-01-02T00:00:00Z",
    last_activity_at: "2026-02-01T00:00:00Z",
    body: "large private body".repeat(10000),
    workflow: { states: [] },
  } as unknown as Ticket;
  const groups: GroupNode[] = [
    {
      id: "G-1",
      title: "Root",
      description: "searchable description",
      status: "triage",
      repo: "example",
      labels: ["infra"],
      complete: true,
      created_at: "2026-01-01",
      updated_at: "2026-02-01",
      tickets: [],
      groups: [
        {
          id: "G-2",
          parent: "G-1",
          title: "Child",
          status: "triage",
          complete: true,
          created_at: "2026-01-01",
          updated_at: "2026-02-01",
          tickets: [ticket],
        },
      ],
    },
  ];
  const result = groupListProjection(groups);
  assert.deepEqual(result[0], {
    ...groups[0],
    groups: [
      {
        ...groups[0].groups![0],
        tickets: [
          {
            id: "BW-1",
            title: "Review",
            priority: "P2",
            status: "done",
            updated_at: "2026-01-02T00:00:00Z",
            last_activity_at: "2026-02-01T00:00:00Z",
          },
        ],
      },
    ],
  });
  assert.ok(JSON.stringify(result).length < 1000);
  assert.equal(groups[0].groups![0].tickets![0].body, ticket.body);
});

test("empty and absent group children retain their API shape", () => {
  assert.deepEqual(groupListProjection([]), []);
  const root: GroupNode = {
    id: "G-1",
    title: "Empty",
    status: "triage",
    created_at: "",
    updated_at: "",
  };
  assert.deepEqual(groupListProjection([root]), [root]);
});

test("each nested group can be filtered and sectioned independently of its parent", async () => {
  const { flattenGroups } = await import("./groupList.ts");
  const base = { created_at: "", updated_at: "", complete: true };
  const child = {
    ...base,
    id: "G-2",
    title: "Child",
    parent: "G-1",
    status: "ready",
    repo: "other",
  };
  const root = {
    ...base,
    id: "G-1",
    title: "Parent",
    status: "done",
    repo: "bitwing",
    groups: [child],
  };
  const rows = flattenGroups([root]);
  assert.deepEqual(
    rows.map((g) => g.id),
    ["G-1", "G-2"],
  );
  assert.deepEqual(
    rows.filter((g) => g.status === "ready" && g.repo === "other"),
    [child],
  );
});

test("group progress honors custom workflow terminals independently of group status", async () => {
  const { groupProgress, groupStatusValues } = await import("./groupList.ts");
  const group = {
    id: "G-1",
    title: "Research",
    status: "in_flight",
    complete: true,
    created_at: "",
    updated_at: "",
    tickets: [
      {
        id: "BW-1",
        title: "Research",
        priority: "P2",
        status: "published",
        updated_at: "2026-01-01T00:00:00Z",
        workflow_metadata: {
          name: "published",
          label: "Published",
          order: 10,
          terminal: true,
        },
      },
    ],
  };
  assert.deepEqual(groupProgress(group), { done: 1, total: 1 });
  assert.deepEqual(groupStatusValues(group), ["in_flight"]);
  assert.deepEqual(
    groupProgress({
      ...group,
      status: "done",
      tickets: [
        {
          ...group.tickets[0],
          status: "ready",
          workflow_metadata: {
            name: "ready",
            label: "Ready",
            order: 20,
            terminal: false,
          },
        },
      ],
    }),
    { done: 0, total: 1 },
  );
});

test("saved group filters keep supported URL state and drop unrelated keys", async () => {
  const { groupFilterQuery } = await import("./groupList.ts");
  assert.equal(
    groupFilterQuery(
      "repo=bitwing&show=in_flight&completion=completed&unrelated=value",
    ),
    "show=in_flight&completion=completed&repo=bitwing",
  );
  assert.equal(groupFilterQuery("show=all"), "show=all");
  assert.equal(groupFilterQuery(""), "");
});

function node(id: string, groups?: GroupListNode[]): GroupListNode {
  return {
    id,
    title: id,
    status: "triage",
    complete: false,
    created_at: "2026-01-01",
    updated_at: "2026-01-01",
    ...(groups ? { groups } : {}),
  } as unknown as GroupListNode;
}

test("a filter that matches a grandchild surfaces the root it lives under", () => {
  const root = node("G-1", [node("G-2", [node("G-3")])]);
  assert.equal(
    groupTreeMatches(root, (g) => g.id === "G-3"),
    true,
  );
  assert.equal(
    groupTreeMatches(root, (g) => g.id === "G-9"),
    false,
  );
});

test("sorting a tree orders every level and leaves the input alone", () => {
  const forest = [node("G-2", [node("G-5"), node("G-4")]), node("G-1")];
  const byId = (a: GroupListNode, b: GroupListNode) => a.id.localeCompare(b.id);
  const sorted = sortGroupTree(forest, byId);
  assert.deepEqual(
    sorted.map((g) => g.id),
    ["G-1", "G-2"],
  );
  assert.deepEqual(
    sorted[1].groups?.map((g) => g.id),
    ["G-4", "G-5"],
  );
  assert.deepEqual(
    forest.map((g) => g.id),
    ["G-2", "G-1"],
  );
  assert.deepEqual(
    forest[0].groups?.map((g) => g.id),
    ["G-5", "G-4"],
  );
});
