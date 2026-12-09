"use client";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import type { ChecklistRunPage } from "@/lib/workflows";
import { WorkflowStatus, WorkflowProgress } from "./WorkflowShared";
import { TimeAgo } from "./TimeAgo";

const FILTER_KEY = "bw.workflows.run-filters";
const filterQuery = (raw: string) => {
  const source = new URLSearchParams(raw);
  const result = new URLSearchParams();
  for (const key of ["q", "name", "repo", "status"])
    if (source.get(key)) result.set(key, source.get(key)!);
  return result.toString();
};
export function WorkflowRuns({ history }: { history: ChecklistRunPage }) {
  const router = useRouter();
  const params = useSearchParams();
  const initialized = useRef(false);
  const restoring = useRef("");
  const [query, setQuery] = useState(params.get("q") ?? "");
  const [name, setName] = useState(params.get("name") ?? "");
  const [repo, setRepo] = useState(params.get("repo") ?? "");
  const [status, setStatus] = useState(params.get("status") ?? "in_progress");
  useEffect(() => {
    setQuery(params.get("q") ?? "");
    setName(params.get("name") ?? "");
    setRepo(params.get("repo") ?? "");
    setStatus(params.get("status") ?? "in_progress");
    const current = filterQuery(params.toString());
    if (!initialized.current) {
      initialized.current = true;
      try {
        const saved = filterQuery(localStorage.getItem(FILTER_KEY) ?? "");
        if (!current && saved) {
          restoring.current = saved;
          router.replace(`/workflows/runs?${saved}`);
          return;
        }
      } catch {}
    }
    if (restoring.current && current !== restoring.current) return;
    restoring.current = "";
    try {
      localStorage.setItem(FILTER_KEY, current);
    } catch {}
  }, [params, router]);
  const pageHref = (page: number) => {
    const next = new URLSearchParams(params.toString());
    next.set("page", String(page));
    return `/workflows/runs?${next}`;
  };
  return (
    <>
      <form
        className="workflow-run-filters"
        onSubmit={(event) => {
          event.preventDefault();
          const next = new URLSearchParams({ status });
          for (const [key, value] of Object.entries({ q: query, name, repo }))
            if (value.trim()) next.set(key, value.trim());
          restoring.current = "";
          router.push(`/workflows/runs?${next}`);
        }}
      >
        <label className="workflow-search-label">
          Search
          <input
            aria-label="Search runs"
            className="search-input"
            placeholder="Find a run…"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
        </label>
        <label>
          Status
          <select
            aria-label="Status"
            value={status}
            onChange={(event) => setStatus(event.target.value)}
          >
            <option value="in_progress">In progress</option>
            <option value="done">Done</option>
            <option value="cancelled">Cancelled</option>
            <option value="all">All statuses</option>
          </select>
        </label>
        <label>
          Workflow
          <input
            value={name}
            placeholder="Any workflow"
            onChange={(event) => setName(event.target.value)}
          />
        </label>
        <label>
          Repository
          <input
            value={repo}
            placeholder="Any repository"
            onChange={(event) => setRepo(event.target.value)}
          />
        </label>
        <button>Apply filters</button>
        <Link href="/workflows/runs?status=all" className="meta">
          Clear
        </Link>
      </form>
      <p className="meta">
        {history.total} runs · Filters are remembered on this browser.
      </p>
      {history.runs.length ? (
        <div className="workflow-run-list">
          {history.runs.map((run) => (
            <Link
              key={run.id}
              href={`/workflows/runs/${run.id}`}
              className="card workflow-run-card"
            >
              <div className="workflow-run-identity">
                <span className="meta mono">
                  {run.id} · {run.name} · Template v{run.version}
                </span>
                <h2>{run.title}</h2>
                {run.repo && <span className="chip c-repo">{run.repo}</span>}
              </div>
              <WorkflowStatus status={run.status} />
              <WorkflowProgress
                done={run.required_done}
                total={run.required_total}
              />
              <span className="meta">
                Updated <TimeAgo iso={run.updated_at} />
              </span>
              <span className="workflow-run-arrow" aria-hidden="true">
                →
              </span>
            </Link>
          ))}
        </div>
      ) : (
        <div className="panel empty">
          <h2>No runs here yet</h2>
          <p>Choose a workflow to start, or change the filters.</p>
          <Link href="/workflows">Browse templates →</Link>
        </div>
      )}
      {history.pages > 1 && (
        <nav className="task-pagination" aria-label="Workflow run pages">
          {history.page > 1 && (
            <Link href={pageHref(history.page - 1)}>← Newer runs</Link>
          )}
          <span className="meta">
            Page {history.page} of {history.pages}
          </span>
          {history.page < history.pages && (
            <Link href={pageHref(history.page + 1)}>Older runs →</Link>
          )}
        </nav>
      )}
    </>
  );
}
