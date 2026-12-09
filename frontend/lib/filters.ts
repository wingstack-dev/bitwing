// Facet URL params hold both polarities in one comma list: "ready" includes,
// "-done" excludes. Framework free, so it can run under node --test.

export type Mode = "include" | "exclude";

/** A lone "-" counts as an include, matching the search semantics. */
export function splitSelection(raw: string[]): {
  include: string[];
  exclude: string[];
} {
  const include: string[] = [];
  const exclude: string[] = [];
  for (const v of raw) {
    if (v.startsWith("-") && v.length > 1) exclude.push(v.slice(1));
    else include.push(v);
  }
  return { include, exclude };
}

/** Include and exclude are mutually exclusive per value, so setting one clears
 * the other; toggling an already-set token removes it. */
export function toggleToken(
  current: string[],
  value: string,
  mode: Mode = "include",
): string[] {
  const token = mode === "exclude" ? `-${value}` : value;
  const other = mode === "exclude" ? value : `-${value}`;
  const without = current.filter((v) => v !== token && v !== other);
  return current.includes(token) ? without : [...without, token];
}

/** Passes on at least one include hit when includes exist, and no exclude hit
 * ever. An empty selection matches everything. */
export function matchesSelection(
  values: string[],
  selection: string[],
): boolean {
  const normalizedValues = values.map((value) => value.toLowerCase());
  const parts = splitSelection(selection);
  const include = parts.include.map((value) => value.toLowerCase());
  const exclude = parts.exclude.map((value) => value.toLowerCase());
  if (include.length && !normalizedValues.some((v) => include.includes(v))) return false;
  if (exclude.length && normalizedValues.some((v) => exclude.includes(v))) return false;
  return true;
}

/** ANDs space-separated terms; a "-" prefixed term must be absent instead.
 * Case-insensitive. */
export function matchesSearch(haystack: string, query: string): boolean {
  const hay = haystack.toLowerCase();
  for (const raw of query.toLowerCase().split(/\s+/).filter(Boolean)) {
    const negate = raw.startsWith("-") && raw.length > 1;
    const term = negate ? raw.slice(1) : raw;
    if (hay.includes(term) === negate) return false;
  }
  return true;
}

export type FacetToken = { key: string; value: string; mode: Mode };

/** Pulls facet:value and -facet:value tokens for known keys out of a search
 * string; unknown keys stay in the returned free text. */
export function extractFacetTokens(
  query: string,
  keys: string[],
): { rest: string; tokens: FacetToken[] } {
  const tokens: FacetToken[] = [];
  const rest: string[] = [];
  for (const raw of query.split(/\s+/).filter(Boolean)) {
    const m = /^(-?)([A-Za-z_]+):(.+)$/.exec(raw);
    if (m && keys.includes(m[2].toLowerCase())) {
      tokens.push({
        key: m[2].toLowerCase(),
        value: m[3],
        mode: m[1] ? "exclude" : "include",
      });
    } else {
      rest.push(raw);
    }
  }
  return { rest: rest.join(" "), tokens };
}

export const DATE_WINDOWS = [
  { key: "today", label: "today" },
  { key: "7d", label: "last 7d" },
  { key: "30d", label: "last 30d" },
] as const;

/** Epoch-ms lower bound, or null for an unknown window. */
export function dateWindowStart(
  win: string,
  now: Date = new Date(),
): number | null {
  switch (win) {
    case "today": {
      const d = new Date(now);
      d.setHours(0, 0, 0, 0);
      return d.getTime();
    }
    case "7d":
      return now.getTime() - 7 * 86400000;
    case "30d":
      return now.getTime() - 30 * 86400000;
    default:
      return null;
  }
}

/** An empty or unknown window filters nothing; a missing or unparseable
 * timestamp fails a set window. */
export function inDateWindow(
  iso: string | undefined,
  win: string,
  now: Date = new Date(),
): boolean {
  const start = dateWindowStart(win, now);
  if (start === null) return true;
  if (!iso) return false;
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return false;
  return ts >= start;
}

export function dateWindowLabel(win: string): string {
  return DATE_WINDOWS.find((w) => w.key === win)?.label ?? win;
}

export type SortDir = "asc" | "desc";
export type SortSpec = { key: string; dir: SortDir };

/** Parses "updated-desc" style URL values, falling back when unparseable. */
export function parseSortSpec(
  raw: string | null | undefined,
  allowedKeys: string[],
  fallback: SortSpec,
): SortSpec {
  if (!raw) return fallback;
  const m = /^([a-z]+)-(asc|desc)$/.exec(raw);
  if (!m || !allowedKeys.includes(m[1])) return fallback;
  return { key: m[1], dir: m[2] as SortDir };
}

export function formatSortSpec(spec: SortSpec): string {
  return `${spec.key}-${spec.dir}`;
}

export type GroupSortable = {
  title: string;
  created_at: string;
  updated_at: string;
};

/** "title" compares numeric-aware; ties break on title ascending so the order
 * is stable. */
export function compareGroups(
  a: GroupSortable,
  b: GroupSortable,
  spec: SortSpec,
): number {
  const dir = spec.dir === "asc" ? 1 : -1;
  if (spec.key === "title") {
    return (
      dir *
      a.title.localeCompare(b.title, undefined, {
        numeric: true,
        sensitivity: "base",
      })
    );
  }
  const field = spec.key === "created" ? "created_at" : "updated_at";
  const av = Date.parse(a[field]) || 0;
  const bv = Date.parse(b[field]) || 0;
  if (av !== bv) return dir * (av - bv);
  return a.title.localeCompare(b.title, undefined, { numeric: true });
}
