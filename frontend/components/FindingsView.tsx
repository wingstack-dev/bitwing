"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useRouter, useSearchParams } from "next/navigation";
import Link from "next/link";
import {
  BREACH_BUDGET,
  SUSTAIN_RUNS,
  getFindings,
  hasEarnedTicket,
  type Finding,
  type FindingFacets,
  type FindingFilter,
} from "@/lib/api";
import {
  dismissFindingAction,
  promoteFindingAction,
  recordFindingAction,
} from "@/app/findings/actions";
import {
  FINDING_PAGE_SIZE,
  findingFacetValues,
  findingKind,
  findingMatchesSearch,
  findingSource,
  findingTicketFacetOptions,
  normalizeFindingFacetToken,
  normalizeFindingFacetTokens,
  reconcileFindingHead,
  type FindingFacetKey,
} from "@/lib/findings";
import {
  matchesSelection,
  splitSelection,
  toggleToken,
  type FacetToken,
  type Mode,
} from "@/lib/filters";
import { FilterableValue } from "./FilterableValue";
import { FilterBar, type FacetConfig } from "./FilterBar";
import { Tooltip } from "./Tooltip";
import { TimeAgo } from "./TimeAgo";
import { StatusBadge } from "./StatusBadge";
import { toast } from "./Toasts";

const FACETS: { key: FindingFacetKey; label: string }[] = [
  { key: "kind", label: "KIND" },
  { key: "severity", label: "SEVERITY" },
  { key: "status", label: "STATUS" },
  { key: "repo", label: "REPO" },
  { key: "label", label: "LABEL" },
  { key: "source", label: "SOURCE" },
  { key: "ticket", label: "TICKET" },
];
const KIND_ORDER = [
  "friction",
  "security",
  "bug",
  "convention",
  "docs-drift",
  "check",
];
const SEVERITIES = ["critical", "high", "medium", "low"];
const STATUSES = ["open", "promoted", "resolved", "wont_fix"];
const TERMINAL = new Set(["resolved", "wont_fix"]);

function filterFromKey(key: string): FindingFilter {
  const params = new URLSearchParams(key);
  const filter = Object.fromEntries(
    FACETS.map(({ key: facet }) => [facet, params.get(facet) || undefined]),
  ) as FindingFilter;
  filter.ticket = params.get("ticket") || undefined;
  filter.q = params.get("q") || undefined;
  return filter;
}

function FindingForm({
  defaultKind,
  onCancel,
  onCreated,
}: {
  defaultKind: string;
  onCancel: () => void;
  onCreated: (id?: number) => void;
}) {
  const [kind, setKind] = useState(defaultKind);
  const [message, setMessage] = useState("");
  const [severity, setSeverity] = useState("medium");
  const [repo, setRepo] = useState("");
  const [ticket, setTicket] = useState("");
  const [labels, setLabels] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        onCancel();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onCancel]);

  const canSubmit = kind.trim() !== "" && message.trim() !== "" && !busy;

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    const res = await recordFindingAction({
      kind: kind.trim(),
      message: message.trim(),
      severity,
      repo: repo.trim() || undefined,
      ticket: ticket.trim() || undefined,
      labels: labels
        .split(/[\s,]+/)
        .map((label) => label.trim())
        .filter(Boolean),
    });
    setBusy(false);
    if (res.error) {
      toast(res.error, "error");
      return;
    }
    toast(`Finding #${res.id ?? "?"} recorded`, "success");
    onCreated(res.id);
  };

  return createPortal(
    <div className="editor-overlay" onClick={onCancel}>
      <div
        className="card"
        style={{ maxWidth: 680, width: "100%", margin: "auto" }}
        onClick={(e) => e.stopPropagation()}
      >
        <h2 style={{ margin: 0 }}>New finding</h2>

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          observation
        </label>
        <textarea
          className="body-input"
          style={{ minHeight: 120 }}
          placeholder="What did you observe? The first line becomes the title."
          value={message}
          onChange={(e) => setMessage(e.target.value)}
          autoFocus
        />

        <div
          style={{
            display: "flex",
            gap: 12,
            marginTop: 12,
            flexWrap: "wrap",
          }}
        >
          <div>
            <label className="meta" style={{ display: "block" }}>
              kind
            </label>
            <input
              className="field-input"
              list="finding-kind-options"
              value={kind}
              onChange={(e) => setKind(e.target.value)}
            />
            <datalist id="finding-kind-options">
              {KIND_ORDER.filter((value) => value !== "check").map((value) => (
                <option key={value} value={value} />
              ))}
            </datalist>
          </div>
          <div>
            <label className="meta" style={{ display: "block" }}>
              severity
            </label>
            <select
              className="field-select"
              value={severity}
              onChange={(e) => setSeverity(e.target.value)}
            >
              {SEVERITIES.map((value) => (
                <option key={value} value={value}>
                  {value}
                </option>
              ))}
            </select>
          </div>
          <div style={{ flex: 1, minWidth: 160 }}>
            <label className="meta" style={{ display: "block" }}>
              ticket
            </label>
            <input
              className="field-input wide"
              placeholder="optional · BW-12"
              value={ticket}
              onChange={(e) => setTicket(e.target.value)}
            />
          </div>
        </div>

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          repo
        </label>
        <input
          className="field-input wide"
          placeholder="optional · bitwing"
          value={repo}
          onChange={(e) => setRepo(e.target.value)}
        />

        <label className="meta" style={{ marginTop: 12, display: "block" }}>
          Labels can be separated by spaces or commas.
        </label>
        <input
          className="field-input wide"
          placeholder="optional · tooling retro"
          value={labels}
          onChange={(e) => setLabels(e.target.value)}
        />

        <div
          className="btn-row"
          style={{ marginTop: 16, justifyContent: "flex-end" }}
        >
          <button className="btn-secondary" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
          <button onClick={submit} disabled={!canSubmit}>
            {busy ? "Recording…" : "Record finding"}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}

function DetailPanel({
  finding,
  onClose,
  onMutated,
}: {
  finding: Finding;
  onClose: () => void;
  onMutated: (finding: Finding) => void;
}) {
  const router = useRouter();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);

  const close = useCallback(() => {
    router.refresh();
    onClose();
  }, [router, onClose]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        close();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [close]);

  const earned = hasEarnedTicket(finding);
  const source = findingSource(finding);

  const promote = async () => {
    if (
      !earned &&
      !confirm(
        `"${finding.title}" has not earned a ticket: ` +
          `sustain ${finding.streak}/${SUSTAIN_RUNS} consecutive runs, ` +
          `budget ${finding.breaches}/${BREACH_BUDGET} breaches.\n\n` +
          `Promote it anyway?`,
      )
    ) {
      return;
    }
    setBusy(true);
    const res = await promoteFindingAction(
      finding.id,
      undefined,
      undefined,
      !earned,
    );
    setBusy(false);
    if (res.error) {
      toast(res.error, "error");
      return;
    }
    toast(`Promoted to ${res.ticket ?? "a ticket"}`, "success");
    if (res.finding) onMutated(res.finding);
    close();
  };

  const dismiss = async () => {
    if (!reason.trim()) {
      toast("A reason is required to dismiss a finding", "error");
      return;
    }
    setBusy(true);
    const res = await dismissFindingAction(finding.id, reason.trim());
    setBusy(false);
    if (res.error) {
      toast(res.error, "error");
      return;
    }
    toast("Finding dismissed as wont_fix", "success");
    if (res.finding) onMutated(res.finding);
    close();
  };

  const canPromote = finding.status === "open";
  const canDismiss = finding.status === "open" || finding.status === "resolved";

  return createPortal(
    <div className="editor-overlay" onClick={close}>
      <div
        className="card"
        style={{ maxWidth: 640, width: "100%", margin: "auto" }}
        onClick={(e) => e.stopPropagation()}
      >
        <div
          style={{
            display: "flex",
            alignItems: "baseline",
            gap: 10,
            flexWrap: "wrap",
          }}
        >
          <span className={`sev ${finding.severity}`}>{finding.severity}</span>
          <h2 style={{ margin: 0, flex: 1 }}>{finding.title}</h2>
          <StatusBadge status={finding.status} />
        </div>

        <div className="meta" style={{ marginTop: 8 }}>
          kind <strong>{findingKind(finding)}</strong>
          {source && (
            <>
              {" "}· source <strong>{source}</strong>
            </>
          )}{" "}
          · fingerprint <code>{finding.fingerprint}</code>
        </div>
        {(finding.repo || finding.actor || (finding.labels?.length ?? 0) > 0) && (
          <div
            className="meta"
            style={{ marginTop: 4, display: "flex", gap: 8, flexWrap: "wrap" }}
          >
            {finding.repo && <span>repo {finding.repo}</span>}
            {finding.actor && <span>by {finding.actor}</span>}
            {finding.labels?.map((label) => (
              <span key={label} className="chip c-label">
                {label}
              </span>
            ))}
          </div>
        )}
        <div
          className="meta"
          style={{ marginTop: 4, display: "flex", gap: 12 }}
        >
          <span>
            first seen <TimeAgo iso={finding.first_seen} />
          </span>
          <span>
            last seen <TimeAgo iso={finding.last_seen} />
          </span>
        </div>
        <div className="meta" style={{ marginTop: 4 }}>
          sustain {finding.streak}/{SUSTAIN_RUNS} consecutive runs, budget{" "}
          {finding.breaches}/{BREACH_BUDGET} breaches &middot;{" "}
          {earned ? "has earned a ticket" : "stays in the ledger"}
        </div>

        {finding.linked_ticket && (
          <p className="meta" style={{ marginTop: 8 }}>
            observed during{" "}
            <Link
              href={`/tasks/${finding.linked_ticket}`}
              className="chip c-repo"
            >
              {finding.linked_ticket}
            </Link>
          </p>
        )}
        {finding.ticket && (
          <p className="meta" style={{ marginTop: 8 }}>
            promoted to{" "}
            <Link href={`/tasks/${finding.ticket}`} className="chip c-repo">
              {finding.ticket}
            </Link>
          </p>
        )}
        {finding.dismiss_reason && (
          <p className="meta" style={{ marginTop: 8 }}>
            dismissed: {finding.dismiss_reason}
          </p>
        )}

        {finding.detail && (
          <pre
            className="mono"
            style={{
              whiteSpace: "pre-wrap",
              marginTop: 12,
              background: "var(--surface-2)",
              padding: 12,
              borderRadius: 8,
            }}
          >
            {finding.detail}
          </pre>
        )}

        {canDismiss && (
          <div style={{ marginTop: 14 }}>
            <label className="meta">
              dismiss reason (durable, never re-litigated)
            </label>
            <input
              className="field-input wide"
              placeholder="why this finding is wont_fix"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
            />
          </div>
        )}

        <div
          className="btn-row"
          style={{ marginTop: 14, justifyContent: "flex-end" }}
        >
          <button className="btn-secondary" onClick={close} disabled={busy}>
            Close
          </button>
          {canDismiss && (
            <button className="btn-danger" onClick={dismiss} disabled={busy}>
              Dismiss
            </button>
          )}
          {canPromote && (
            <button
              className={earned ? "btn-success" : "btn-secondary"}
              onClick={promote}
              disabled={busy}
            >
              {earned ? "Promote to ticket" : "Promote anyway"}
            </button>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

export function FindingsView({
  findings: initialFindings,
  facetCounts,
  hasMore: initialHasMore,
}: {
  findings: Finding[];
  facetCounts: FindingFacets;
  hasMore: boolean;
}) {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [openId, setOpenId] = useState<number | null>(null);
  const [creating, setCreating] = useState(false);
  const [historyPage, setHistoryPage] = useState({
    rows: initialFindings,
    hasMore: initialHasMore,
  });
  const [loadingMore, setLoadingMore] = useState(false);
  const filterKey = searchParams.toString();
  const previousFilterKey = useRef(filterKey);
  const activeFilterKey = useRef(filterKey);
  activeFilterKey.current = filterKey;
  const findings = historyPage.rows;
  const hasMore = historyPage.hasMore;

  const query = searchParams.get("q") ?? "";
  const selected = useMemo(
    () =>
      Object.fromEntries(
        FACETS.map(({ key }) => [
          key,
          normalizeFindingFacetTokens(searchParams.get(key)),
        ]),
      ) as Record<FindingFacetKey, string[]>,
    [searchParams],
  );
  const hasActiveFilter =
    query.trim() !== "" || Object.values(selected).some((values) => values.length);
  const ledgerHasFindings =
    findings.length > 0 ||
    Object.values(facetCounts).some((counts) =>
      counts?.some(({ count }) => count > 0),
    );

  useEffect(() => {
    const refreshed = { rows: initialFindings, hasMore: initialHasMore };
    if (filterKey !== previousFilterKey.current) {
      previousFilterKey.current = filterKey;
      setHistoryPage(refreshed);
      return;
    }
    setHistoryPage((current) => reconcileFindingHead(current, refreshed));
  }, [filterKey, initialFindings, initialHasMore]);

  const setParams = (mutate: (params: URLSearchParams) => void) => {
    const params = new URLSearchParams(searchParams.toString());
    mutate(params);
    router.replace(`/findings${params.toString() ? `?${params}` : ""}`, {
      scroll: false,
    });
  };

  const mutateTokens = (params: URLSearchParams, changes: FacetToken[]) => {
    for (const change of changes) {
      const current = normalizeFindingFacetTokens(params.get(change.key));
      const next = toggleToken(
        current,
        normalizeFindingFacetToken(change.value),
        change.mode,
      );
      if (next.length) params.set(change.key, next.join(","));
      else params.delete(change.key);
    }
  };
  const applyTokens = (changes: FacetToken[]) =>
    setParams((params) => mutateTokens(params, changes));
  const toggleValue = (
    key: FindingFacetKey,
    value: string,
    mode: Mode = "include",
  ) => applyTokens([{ key, value, mode }]);

  const facetsConfig = useMemo<FacetConfig[]>(() => {
    const countBy = (key: FindingFacetKey) =>
      new Map((facetCounts[key] ?? []).map(({ value, count }) => [value, count]));
    const options = (counts: Map<string, number>, order?: string[]) => {
      const values = order
        ? [
            ...order,
            ...[...counts.keys()]
              .filter((value) => !order.includes(value))
              .sort(),
          ]
        : [...counts.keys()].sort();
      return values.map((value) => ({ value, count: counts.get(value) }));
    };

    return [
      { key: "kind", label: "KIND", options: options(countBy("kind"), KIND_ORDER) },
      {
        key: "severity",
        label: "SEVERITY",
        options: options(countBy("severity"), SEVERITIES),
      },
      {
        key: "status",
        label: "STATUS",
        options: options(countBy("status"), STATUSES),
      },
      { key: "repo", label: "REPO", options: options(countBy("repo")) },
      { key: "label", label: "LABEL", options: options(countBy("label")) },
      { key: "source", label: "SOURCE", options: options(countBy("source")) },
      {
        key: "ticket",
        label: "TICKET",
        options: findingTicketFacetOptions(findings, selected.ticket).map(
          (value) => ({ value }),
        ),
      },
    ];
  }, [facetCounts, findings, selected.ticket]);

  const filtered = useMemo(() => {
    const { include: shownStatuses } = splitSelection(selected.status);
    return findings.filter((finding) => {
      for (const { key } of FACETS) {
        const values = findingFacetValues(finding, key);
        if (!matchesSelection(values, selected[key])) return false;
      }
      if (!shownStatuses.length && TERMINAL.has(finding.status)) return false;
      return findingMatchesSearch(finding, query);
    });
  }, [findings, query, selected]);

  const selectedKinds = splitSelection(selected.kind).include;
  const defaultKind =
    selectedKinds.length === 1 && selectedKinds[0] !== "check"
      ? selectedKinds[0]
      : "friction";
  const openFinding = findings.find((finding) => finding.id === openId) ?? null;

  const loadMore = async () => {
    if (loadingMore || !hasMore) return;
    const launchKey = filterKey;
    const cursor = findings.at(-1);
    if (!cursor) return;
    setLoadingMore(true);
    const filter = filterFromKey(launchKey);
    filter.limit = FINDING_PAGE_SIZE + 1;
    filter.afterSeverity = cursor.severity;
    filter.afterID = cursor.id;
    try {
      const batch = await getFindings(filter);
      if (activeFilterKey.current !== launchKey) return;
      const page = batch.slice(0, FINDING_PAGE_SIZE);
      setHistoryPage((current) => {
        const byID = new Map(current.rows.map((finding) => [finding.id, finding]));
        for (const finding of page) byID.set(finding.id, finding);
        return { rows: [...byID.values()], hasMore: batch.length > FINDING_PAGE_SIZE };
      });
    } catch {
      if (activeFilterKey.current === launchKey) {
        toast("Could not load more findings", "error");
      }
    } finally {
      setLoadingMore(false);
    }
  };

  return (
    <div className="fade-up">
      <FilterBar
        facets={facetsConfig}
        selection={selected}
        onToggle={applyTokens}
        search={query}
        onSearchChange={(nextQuery, tokens) =>
          setParams((params) => {
            mutateTokens(params, tokens);
            if (nextQuery) params.set("q", nextQuery);
            else params.delete("q");
          })
        }
        searchPlaceholder="Search findings, or use kind:friction"
        onClearAll={() => router.replace("/findings", { scroll: false })}
        trailing={
          <Tooltip content="Record friction or another manual observation">
            <button onClick={() => setCreating(true)}>New finding</button>
          </Tooltip>
        }
      />

      <div className="card-list stagger">
        {filtered.map((finding) => {
          const source = findingSource(finding);
          const hasMetadata =
            source ||
            finding.repo ||
            finding.linked_ticket ||
            (finding.labels?.length ?? 0) > 0;
          return (
            <button
              key={finding.id}
              className="card hoverable"
              style={{ textAlign: "left", width: "100%" }}
              onClick={() => setOpenId(finding.id)}
            >
              <div
                style={{
                  display: "flex",
                  justifyContent: "space-between",
                  alignItems: "baseline",
                  gap: 12,
                  flexWrap: "wrap",
                }}
              >
                <span onClick={(e) => e.stopPropagation()}>
                  <FilterableValue
                    label="severity"
                    value={finding.severity}
                    onFilter={(mode) =>
                      toggleValue("severity", finding.severity, mode)
                    }
                  >
                    <span className={`sev ${finding.severity}`}>
                      {finding.severity}
                    </span>
                  </FilterableValue>
                </span>
                <span style={{ flex: 1, fontWeight: 600 }}>
                  {finding.title}
                </span>
                <span onClick={(e) => e.stopPropagation()}>
                  <FilterableValue
                    label="kind"
                    value={findingKind(finding)}
                    onFilter={(mode) =>
                      toggleValue("kind", findingKind(finding), mode)
                    }
                  >
                    <span className="chip c-kind">{findingKind(finding)}</span>
                  </FilterableValue>
                </span>
                {finding.ticket && (
                  <span className="chip c-repo">{finding.ticket}</span>
                )}
                <span onClick={(e) => e.stopPropagation()}>
                  <FilterableValue
                    label="status"
                    value={finding.status}
                    onFilter={(mode) =>
                      toggleValue("status", finding.status, mode)
                    }
                  >
                    <StatusBadge status={finding.status} />
                  </FilterableValue>
                </span>
                <TimeAgo iso={finding.last_seen} />
              </div>
              {hasMetadata && (
                <div
                  className="meta"
                  style={{
                    marginTop: 5,
                    display: "flex",
                    alignItems: "center",
                    gap: 8,
                    flexWrap: "wrap",
                  }}
                  onClick={(e) => e.stopPropagation()}
                >
                  {source && (
                    <FilterableValue
                      label="source"
                      value={source}
                      onFilter={(mode) => toggleValue("source", source, mode)}
                    >
                      {source}
                    </FilterableValue>
                  )}
                  {finding.repo && (
                    <FilterableValue
                      label="repo"
                      value={finding.repo}
                      onFilter={(mode) =>
                        toggleValue("repo", finding.repo ?? "", mode)
                      }
                    >
                      {finding.repo}
                    </FilterableValue>
                  )}
                  {finding.linked_ticket && (
                    <FilterableValue
                      label="ticket"
                      value={finding.linked_ticket}
                      onFilter={(mode) =>
                        toggleValue("ticket", finding.linked_ticket ?? "", mode)
                      }
                    >
                      <span className="chip c-repo">{finding.linked_ticket}</span>
                    </FilterableValue>
                  )}
                  {finding.labels?.map((label) => (
                    <FilterableValue
                      key={label}
                      label="label"
                      value={label}
                      onFilter={(mode) => toggleValue("label", label, mode)}
                    >
                      <span className="chip c-label">{label}</span>
                    </FilterableValue>
                  ))}
                </div>
              )}
            </button>
          );
        })}
        {filtered.length === 0 && (
          <div className="empty">
            {!hasActiveFilter && !ledgerHasFindings
              ? "No findings yet. Record friction or another observation above."
              : "No findings match."}
          </div>
        )}
      </div>
      {hasMore && (
        <button onClick={loadMore} disabled={loadingMore}>
          {loadingMore
            ? "Loading…"
            : `Load more findings (${findings.length} loaded)`}
        </button>
      )}

      {creating && (
        <FindingForm
          defaultKind={defaultKind}
          onCancel={() => setCreating(false)}
          onCreated={() => {
            setCreating(false);
            router.refresh();
          }}
        />
      )}
      {openFinding && (
        <DetailPanel
          key={openFinding.id}
          finding={openFinding}
          onClose={() => setOpenId(null)}
          onMutated={(updated) =>
            setHistoryPage((current) => ({
              ...current,
              rows: current.rows.map((finding) =>
                finding.id === updated.id ? updated : finding,
              ),
            }))
          }
        />
      )}
    </div>
  );
}
