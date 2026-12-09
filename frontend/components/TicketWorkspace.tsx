"use client";

import {
  createContext,
  useContext,
  useEffect,
  useOptimistic,
  useRef,
  useTransition,
  type ReactNode,
} from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";

type WorkspaceContext = {
  selected: string | null;
  selectTicket: (id: string | null) => void;
  ticketHref: (id: string) => string;
};
const Context = createContext<WorkspaceContext | null>(null);
export const useTicketWorkspace = () => useContext(Context);

export function TicketWorkspace({
  children,
  detail,
  selectedTicket,
  title,
}: {
  children: ReactNode;
  detail: ReactNode;
  selectedTicket: string | null;
  title: string;
}) {
  const router = useRouter();
  const pathname = usePathname();
  const search = useSearchParams();
  const [pending, startTransition] = useTransition();
  const [selected, setSelected] = useOptimistic(selectedTicket);
  const listRef = useRef<HTMLDivElement>(null);
  const detailRef = useRef<HTMLElement>(null);
  const focusedTicket = useRef<string | null>(selected);

  const href = (id: string | null) => {
    const params = new URLSearchParams(search.toString());
    if (id) params.set("ticket", id);
    else params.delete("ticket");
    return `${pathname}${params.size ? `?${params}` : ""}`;
  };
  const selectTicket = (id: string | null) => {
    if (id) focusedTicket.current = id;
    startTransition(() => {
      setSelected(id);
      router.push(href(id), { scroll: false });
    });
  };
  const latest = useRef({ selected, selectTicket });
  latest.current = { selected, selectTicket };

  useEffect(() => {
    if (selected) focusedTicket.current = selected;
    const row = Array.from(
      listRef.current?.querySelectorAll<HTMLElement>("[data-ticket-id]") ?? [],
    ).find((el) => el.dataset.ticketId === (selected ?? focusedTicket.current));
    if (!selected && focusedTicket.current) row?.focus({ preventScroll: true });
    row?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const target = event.target instanceof HTMLElement ? event.target : null;
      if (
        event.defaultPrevented ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey ||
        target?.closest("input, textarea, select, [contenteditable=true]") ||
        document.querySelector(
          ".cmdk-backdrop, .editor-overlay, [role=dialog], .value-menu, .facet-menu",
        )
      )
        return;
      const { selected: current, selectTicket: select } = latest.current;
      const rows = Array.from(
        listRef.current?.querySelectorAll<HTMLElement>("[data-ticket-id]") ??
          [],
      ).filter((row) => row.getClientRects().length > 0);
      const inDetail = detailRef.current?.contains(target);
      const focusList = () => {
        const row = rows.find(
          (el) => el.dataset.ticketId === (current ?? focusedTicket.current),
        );
        (row ?? listRef.current)?.focus({ preventScroll: true });
      };
      if (event.key === "Escape") {
        if (!current) return;
        event.preventDefault();
        select(null);
        focusList();
      } else if (event.key === "h" || event.key === "ArrowLeft") {
        event.preventDefault();
        focusList();
      } else if (event.key === "l" || event.key === "ArrowRight") {
        if (!current) return;
        event.preventDefault();
        detailRef.current?.focus({ preventScroll: true });
      } else if (
        !inDetail &&
        ["j", "k", "ArrowDown", "ArrowUp", "Enter"].includes(event.key)
      ) {
        if (!rows.length) return;
        // Buttons and links inside a row retain their native Enter action.
        if (
          event.key === "Enter" &&
          target?.closest("button, a, summary") &&
          !target.matches("[data-ticket-id]")
        )
          return;
        event.preventDefault();
        const index = rows.findIndex(
          (el) => el.dataset.ticketId === (focusedTicket.current ?? current),
        );
        const next =
          event.key === "Enter"
            ? Math.max(index, 0)
            : index < 0
              ? 0
              : Math.max(
                  0,
                  Math.min(
                    rows.length - 1,
                    index + (["j", "ArrowDown"].includes(event.key) ? 1 : -1),
                  ),
                );
        const row = rows[next];
        const id = row.dataset.ticketId!;
        focusedTicket.current = id;
        select(event.key === "Enter" && current === id ? null : id);
        row.focus({ preventScroll: true });
        row.scrollIntoView({ block: "nearest" });
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  return (
    <Context.Provider
      value={{ selected, selectTicket, ticketHref: (id) => href(id) }}
    >
      <div className="ticket-workspace-toolbar">
        <h1>{title}</h1>
        <span className="meta workspace-hint">
          j/k move · Enter toggle · Esc close · h/l panes
        </span>
      </div>
      <div className={`ticket-workspace${selected ? " is-split" : ""}`}>
        <div
          ref={listRef}
          className="ticket-workspace-list"
          tabIndex={-1}
          aria-label="Ticket list"
        >
          {children}
        </div>
        {selected && (
          <section
            ref={detailRef}
            className="ticket-workspace-detail"
            tabIndex={-1}
            aria-label={`Ticket ${selected}`}
            aria-busy={pending}
            onClickCapture={(event) => {
              if (
                event.button !== 0 ||
                event.metaKey ||
                event.ctrlKey ||
                event.shiftKey ||
                event.altKey
              )
                return;
              const link = (event.target as HTMLElement).closest("a");
              const match = link
                ?.getAttribute("href")
                ?.match(/^\/tasks\/([^/?#]+)$/);
              if (match) {
                event.preventDefault();
                event.stopPropagation();
                selectTicket(decodeURIComponent(match[1]));
              }
            }}
          >
            <div className="ticket-pane-toolbar">
              <span className="meta mono">{selected}</span>
              <button
                className="facet-btn"
                aria-label="Close ticket"
                onClick={() => selectTicket(null)}
              >
                Close <kbd>Esc</kbd>
              </button>
            </div>
            {selected === selectedTicket ? (
              detail
            ) : (
              <p className="meta" role="status">
                Loading ticket…
              </p>
            )}
          </section>
        )}
      </div>
    </Context.Provider>
  );
}
