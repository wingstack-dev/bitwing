"use client";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { useEffect, useRef, useState, useTransition } from "react";
import {
  localSnoozeDate,
  snoozeDateISO,
  snoozeFilterValue,
  type SnoozeRecord,
  type SnoozeFilterValue,
} from "@/lib/snooze";
import { snoozeAction } from "@/app/snooze/actions";
import { Tooltip } from "./Tooltip";
import { toast } from "./Toasts";

export function SnoozeIcon() {
  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className="snooze-icon"
    >
      <circle cx="12" cy="13" r="8" />
      <path d="M12 9v4l3 2M5 3 2 6m17-3 3 3M6 20l-2 2m14-2 2 2" />
    </svg>
  );
}

export function SnoozeBadge({ record }: { record: SnoozeRecord }) {
  const until = record.effective_snoozed_until;
  if (!until) return null;
  const date = new Date(until);
  const description = `Snoozed until ${date.toLocaleString()}${record.snoozed_by_group ? ` by group ${record.snoozed_by_group}` : ""}`;
  return (
    <Tooltip content={description}>
      <span
        className="snooze-badge"
        data-snoozed-until={until}
        title={description}
        suppressHydrationWarning
      >
        <SnoozeIcon />
        <time dateTime={until} suppressHydrationWarning>
          {date.toLocaleDateString(undefined, {
            month: "short",
            day: "numeric",
            year: "numeric",
          })}
        </time>
        <span className="sr-only">
          {record.snoozed_by_group
            ? ` · snoozed by group ${record.snoozed_by_group}`
            : " · snoozed"}
        </span>
      </span>
    </Tooltip>
  );
}

export function SnoozeControls({
  kind,
  recordKey,
  record,
  disabled = false,
}: {
  kind: "ticket" | "group";
  recordKey: string;
  record: SnoozeRecord;
  disabled?: boolean;
}) {
  const router = useRouter();
  const [current, setCurrent] = useState(record);
  const [date, setDate] = useState("");
  const [minimumDate, setMinimumDate] = useState("");
  useEffect(() => {
    const tomorrow = new Date();
    tomorrow.setDate(tomorrow.getDate() + 1);
    setMinimumDate(localSnoozeDate(tomorrow.toISOString()));
  }, []);
  const [pending, startTransition] = useTransition();
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  useEffect(
    () => setCurrent(record),
    [
      record.snoozed_until,
      record.effective_snoozed_until,
      record.snoozed_by_group,
    ],
  );
  const save = (until: string | null) => {
    setError("");
    setNotice("");
    startTransition(async () => {
      try {
        const result = await snoozeAction(kind, recordKey, until);
        if ("error" in result) {
          setError(result.error);
          toast(result.error, "error");
          return;
        }
        setCurrent(result.data);
        setDate("");
        const message = until
          ? "Snooze saved"
          : result.data.snoozed_by_group
            ? `Own snooze cleared; still snoozed by ${result.data.snoozed_by_group}`
            : "Snooze cleared";
        setNotice(message);
        toast(message, "success");
        router.refresh();
      } catch {
        setError("Could not update snooze. Try again.");
      }
    });
  };
  return (
    <div
      className="snooze-controls"
      role="group"
      aria-label={`${kind === "ticket" ? "Ticket" : "Group"} snooze`}
    >
      <div className="snooze-current">
        <span className="meta">Snooze</span>
        {current.effective_snoozed_until ? (
          <SnoozeBadge record={current} />
        ) : (
          <span className="meta">Awake</span>
        )}
      </div>
      {current.snoozed_by_group && (
        <p className="meta snooze-inherited">
          Quieted by{" "}
          <Link href={`/groups/${current.snoozed_by_group}`}>
            {current.snoozed_by_group}
          </Link>
          . Wake that group to remove its snooze.
        </p>
      )}
      <form
        onSubmit={(event) => {
          event.preventDefault();
          const until = snoozeDateISO(date);
          if (!until || new Date(until).getTime() <= Date.now()) {
            setError("Choose a future date. Snoozes end at local midnight.");
            return;
          }
          save(until);
        }}
      >
        <label htmlFor={`snooze-${recordKey}`} className="meta">
          Until date
        </label>
        <div className="snooze-input-row">
          <input
            id={`snooze-${recordKey}`}
            aria-label="Snooze until"
            type="date"
            className="field-input"
            value={date}
            min={minimumDate}
            disabled={pending || disabled}
            required
            onChange={(event) => setDate(event.target.value)}
          />
          <button
            className="btn-secondary btn-sm"
            disabled={pending || disabled || !date}
          >
            {pending ? "Saving…" : "Snooze"}
          </button>
        </div>
      </form>
      <p className="meta snooze-hint">
        Moves {kind === "group" ? "this group" : "built-in tickets"} to triage
        and hides {kind === "group" ? "its members" : "this ticket"} from active
        views until local midnight.
      </p>
      {current.snoozed_until && (
        <button
          type="button"
          className="btn-secondary btn-sm"
          disabled={pending || disabled}
          onClick={() => save(null)}
        >
          {current.snoozed_by_group ? "Clear own snooze" : "Wake now"}
        </button>
      )}
      {error && (
        <p className="snooze-error" role="alert">
          {error}
        </p>
      )}
      {notice && (
        <p className="meta" role="status">
          {notice}
        </p>
      )}
    </div>
  );
}

export function SnoozeFilter({
  value,
  onChange,
}: {
  value: SnoozeFilterValue;
  onChange: (value: SnoozeFilterValue) => void;
}) {
  return (
    <label className="toggle-closed">
      Visibility
      <select
        className="field-select"
        aria-label="Snooze visibility"
        value={value}
        onChange={(event) => onChange(snoozeFilterValue(event.target.value))}
      >
        <option value="active">Active</option>
        <option value="snoozed">Snoozed</option>
        <option value="all">All</option>
      </select>
    </label>
  );
}

export function useTaskSnoozePreference() {
  const router = useRouter();
  const params = useSearchParams();
  const restored = useRef(false);
  const restoring = useRef<string | null>(null);
  useEffect(() => {
    if (!restored.current) {
      restored.current = true;
      if (!params.has("snooze")) {
        try {
          const saved = snoozeFilterValue(
            localStorage.getItem("bw.tasks.snooze"),
          );
          if (saved !== "active") {
            const next = new URLSearchParams(params.toString());
            next.set("snooze", saved);
            next.delete("page");
            next.delete("snapshot");
            restoring.current = saved;
            router.replace(`/tasks?${next}`, { scroll: false });
            return;
          }
        } catch {}
      }
    }
    if (restoring.current && params.get("snooze") !== restoring.current) return;
    restoring.current = null;
    try {
      localStorage.setItem(
        "bw.tasks.snooze",
        snoozeFilterValue(params.get("snooze")),
      );
    } catch {}
  }, [params, router]);
}
