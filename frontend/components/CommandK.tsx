"use client";

import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { searchAction, type SearchResults } from "@/app/search/actions";

type Hit = {
  kind: "ticket";
  key: string;
  label: string;
  detail: string;
  href: string;
};

function toHits(r: SearchResults): Hit[] {
  return r.tickets.map((t) => ({
    kind: "ticket" as const,
    key: t.id,
    label: `${t.id}  ${t.title}`,
    detail: `${t.priority} · ${t.status.replace("_", " ")}`,
    href: `/tasks/${t.id}`,
  }));
}

const OPEN_EVENT = "bitwing:open-command-k";

export function openCommandK() {
  document.dispatchEvent(new Event(OPEN_EVENT));
}

export function CommandK() {
  const router = useRouter();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [hits, setHits] = useState<Hit[]>([]);
  const [selected, setSelected] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const reset = () => {
      setQuery("");
      setHits([]);
      setSelected(0);
    };
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setOpen((o) => !o);
        reset();
      }
      if (e.key === "Escape") setOpen(false);
    };
    const onOpen = () => {
      setOpen(true);
      reset();
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener(OPEN_EVENT, onOpen);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener(OPEN_EVENT, onOpen);
    };
  }, []);

  useEffect(() => {
    if (open) inputRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (!query.trim()) {
      setHits([]);
      return;
    }
    const id = setTimeout(async () => {
      const results = await searchAction(query);
      setHits(toHits(results));
      setSelected(0);
    }, 180);
    return () => clearTimeout(id);
  }, [query]);

  if (!open) return null;

  const go = (hit: Hit) => {
    setOpen(false);
    router.push(hit.href);
  };

  return (
    <div className="cmdk-backdrop" onMouseDown={() => setOpen(false)}>
      <div className="cmdk" onMouseDown={(e) => e.stopPropagation()}>
        <input
          ref={inputRef}
          className="cmdk-input"
          placeholder="Search tickets…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setSelected((s) => Math.min(s + 1, hits.length - 1));
            }
            if (e.key === "ArrowUp") {
              e.preventDefault();
              setSelected((s) => Math.max(s - 1, 0));
            }
            if (e.key === "Enter" && hits[selected]) go(hits[selected]);
          }}
        />
        <div className="cmdk-results">
          {hits.map((h, i) => (
            <button
              key={`${h.kind}:${h.key}`}
              className={`cmdk-hit ${i === selected ? "selected" : ""}`}
              onMouseEnter={() => setSelected(i)}
              onClick={() => go(h)}
            >
              <span className="badge ready">{h.kind}</span>
              <span className="cmdk-label">{h.label}</span>
              <span className="meta">{h.detail}</span>
            </button>
          ))}
          {query.trim() !== "" && hits.length === 0 && (
            <div className="empty">No matches.</div>
          )}
          {query.trim() === "" && (
            <div className="empty">Type to search everything.</div>
          )}
        </div>
      </div>
    </div>
  );
}
