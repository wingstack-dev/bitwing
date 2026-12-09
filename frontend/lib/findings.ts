import type { Finding } from "./api";
import { matchesSearch, splitSelection } from "./filters.ts";

export const FINDING_PAGE_SIZE = 50;

export type FindingFacetKey =
  | "kind"
  | "severity"
  | "status"
  | "repo"
  | "label"
  | "source"
  | "ticket";

export function findingKind(finding: Finding): string {
  return finding.kind;
}

export function findingSource(finding: Finding): string {
  return finding.source;
}

export function normalizeFindingFacetToken(value: string): string {
  return value.trim().toLowerCase();
}

export function normalizeFindingFacetTokens(value: string | null): string[] {
  return value
    ? value
        .split(",")
        .map(normalizeFindingFacetToken)
        .filter(Boolean)
    : [];
}

export function findingTicketFacetOptions(
  findings: Finding[],
  selection: string[],
  limit = 50,
): string[] {
  const parts = splitSelection(selection);
  const selected = [...parts.include, ...parts.exclude].map(
    normalizeFindingFacetToken,
  );
  const visible = findings
    .map((finding) => finding.linked_ticket)
    .filter((value): value is string => Boolean(value))
    .map(normalizeFindingFacetToken)
    .sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
  return [...new Set([...selected, ...visible])].slice(0, limit);
}

const SEVERITY_RANK = new Map([
  ["critical", 0],
  ["high", 1],
  ["medium", 2],
  ["low", 3],
]);

function compareFindingOrder(a: Finding, b: Finding): number {
  const severity =
    (SEVERITY_RANK.get(a.severity) ?? 4) -
    (SEVERITY_RANK.get(b.severity) ?? 4);
  return severity || b.id - a.id;
}

export function reconcileFindingHead(
  current: { rows: Finding[]; hasMore: boolean },
  refreshed: { rows: Finding[]; hasMore: boolean },
): { rows: Finding[]; hasMore: boolean } {
  if (!refreshed.hasMore || refreshed.rows.length === 0) return refreshed;

  const refreshedIDs = new Set(refreshed.rows.map(({ id }) => id));
  const overlaps = current.rows.some(({ id }) => refreshedIDs.has(id));
  const boundary = refreshed.rows.at(-1)!;
  const tail = current.rows.filter(
    (finding) =>
      !refreshedIDs.has(finding.id) &&
      compareFindingOrder(finding, boundary) > 0,
  );
  return {
    rows: [...refreshed.rows, ...tail],
    hasMore: current.hasMore || !overlaps,
  };
}

export function findingFacetValues(
  finding: Finding,
  key: FindingFacetKey,
): string[] {
  switch (key) {
    case "kind":
      return [findingKind(finding)];
    case "severity":
      return [finding.severity];
    case "status":
      return [finding.status];
    case "repo":
      return finding.repo ? [finding.repo] : [];
    case "label":
      return finding.labels ?? [];
    case "source": {
      const source = findingSource(finding);
      return source ? [source] : [];
    }
    case "ticket":
      return finding.linked_ticket ? [finding.linked_ticket] : [];
  }
}

export function findingMatchesSearch(
  finding: Finding,
  query: string,
): boolean {
  return matchesSearch(
    [
      finding.title,
      finding.detail ?? "",
      findingKind(finding),
      finding.source,
      finding.repo ?? "",
      finding.actor ?? "",
      finding.fingerprint,
      finding.linked_ticket ?? "",
      finding.ticket ?? "",
      ...(finding.labels ?? []),
    ].join(" "),
    query,
  );
}
