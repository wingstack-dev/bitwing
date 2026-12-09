"use client";

import { useEffect, useState } from "react";
import { describeHold, type LedgerReport } from "@/lib/ledger";

// The badge answers the question a client machine cannot answer from its
// own config: which machine's ledger this board is showing.
export function LedgerHolder() {
  const [rep, setRep] = useState<LedgerReport | null>(null);
  useEffect(() => {
    let alive = true;
    const load = async () => {
      try {
        const res = await fetch("/api/ledger", { cache: "no-store" });
        if (!res.ok) return;
        const body = (await res.json()) as LedgerReport;
        if (alive) setRep(body);
      } catch {
        // safety: a board without its API still renders; the badge just stays quiet.
      }
    };
    void load();
    const timer = setInterval(load, 30_000);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);
  if (!rep) return null;
  const d = describeHold(rep);
  const since = rep.since ? ` since ${new Date(rep.since).toLocaleString()}` : "";
  return (
    <div className="ledger-holder" title={`${d.label}${since}`}>
      <span className={`badge ${d.tone}`}>{d.label}</span>
    </div>
  );
}
