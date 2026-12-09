export type LedgerReport = {
  host: string;
  state: string;
  holder?: string;
  since?: string;
  released: boolean;
  held_here: boolean;
};

/**
 * describeHold turns the ledger report into the one line the sidebar shows:
 * where the ledger lives from this dashboard's point of view. The dashboard
 * always runs on the machine that serves the ledger, so "held here" names
 * the machine a client is pointed at.
 */
export function describeHold(rep: LedgerReport): {
  label: string;
  tone: "done" | "open" | "blocked";
} {
  if (rep.held_here) return { label: `ledger held by ${rep.host}`, tone: "done" };
  if (rep.state === "held" && rep.holder)
    return { label: `ledger held by ${rep.holder}`, tone: "blocked" };
  if (rep.state === "released" && rep.holder)
    return { label: `ledger released by ${rep.holder}`, tone: "open" };
  return { label: `ledger on ${rep.host}, unclaimed`, tone: "open" };
}
