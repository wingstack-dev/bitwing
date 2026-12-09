"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  DATE_WINDOWS,
  dateWindowLabel,
  extractFacetTokens,
  splitSelection,
  type FacetToken,
} from "@/lib/filters";

export type FacetOption = {
  value: string;
  /** Falls back to the value. */
  label?: string;
  count?: number;
};

export type FacetConfig = {
  key: string;
  label: string;
  options: FacetOption[];
};

export type DateSelection = { created?: string; updated?: string };

/**
 * FilterBar is the shared facet-filter row. The caller owns the state (usually
 * URL params) and receives every change through callbacks; `selection` holds
 * raw tokens where a "-" prefix means exclude.
 */
export function FilterBar({
  facets,
  selection,
  onToggle,
  search = "",
  onSearchChange,
  searchPlaceholder = "Search: space between filters. Use prefix - to negate.",
  dates,
  onDateChange,
  onClearAll,
  children,
  trailing,
}: {
  facets: FacetConfig[];
  selection: Record<string, string[]>;
  onToggle: (changes: FacetToken[]) => void;
  search?: string;
  /** Apply the text and the tokens in ONE state write: two separate
   * router.replace calls from the same snapshot lose the first. */
  onSearchChange?: (q: string, tokens: FacetToken[]) => void;
  searchPlaceholder?: string;
  dates?: DateSelection;
  onDateChange?: (field: "created" | "updated", win: string) => void;
  onClearAll: () => void;
  children?: ReactNode;
  trailing?: ReactNode;
}) {
  const [openMenu, setOpenMenu] = useState<string | null>(null);
  const [draft, setDraft] = useState(search);
  const barRef = useRef<HTMLDivElement>(null);

  useEffect(() => setDraft(search), [search]);

  useEffect(() => {
    const close = (e: MouseEvent) => {
      if (barRef.current && !barRef.current.contains(e.target as Node))
        setOpenMenu(null);
    };
    const esc = (e: KeyboardEvent) => {
      if (e.key === "Escape" && openMenu !== null) {
        e.preventDefault();
        e.stopPropagation();
        setOpenMenu(null);
      }
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", esc, true);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", esc, true);
    };
  }, [openMenu]);

  useEffect(() => {
    if (draft === search) return;
    const id = setTimeout(() => {
      const keys = facets.map((f) => f.key);
      const { rest, tokens } = extractFacetTokens(draft, keys);
      if (tokens.length) setDraft(rest);
      onSearchChange?.(rest, tokens);
    }, 250);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draft]);

  const tokensOf = (key: string) => selection[key] ?? [];

  const searchTerms = search.split(/\s+/).filter(Boolean);
  const rewriteSearch = (terms: string[]) => {
    const next = terms.join(" ");
    setDraft(next);
    onSearchChange?.(next, []);
  };

  const activeChips = facets.flatMap((f) => {
    const { include, exclude } = splitSelection(tokensOf(f.key));
    return [
      ...include.map((value) => ({ facet: f.key, value, excluded: false })),
      ...exclude.map((value) => ({ facet: f.key, value, excluded: true })),
    ];
  });
  const dateChips = (["created", "updated"] as const).filter(
    (field) => dates?.[field],
  );
  const anyFilters =
    activeChips.length > 0 || dateChips.length > 0 || search.trim() !== "";

  return (
    <div ref={barRef}>
      <div className="filter-bar">
        {onSearchChange && (
          <input
            className="search-input"
            placeholder={searchPlaceholder}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
        )}
        {facets.map((f) => {
          const tokens = tokensOf(f.key);
          const count = tokens.length;
          return (
            <div key={f.key} className="facet">
              <button
                className={`facet-btn f-${f.key} ${count ? "active" : ""}`}
                onClick={() => setOpenMenu(openMenu === f.key ? null : f.key)}
              >
                {f.label}
                {count > 0 && ` (${count})`} ▾
              </button>
              {openMenu === f.key && (
                <div className="facet-menu">
                  {f.options.length === 0 && (
                    <div className="empty">no values yet</div>
                  )}
                  {f.options.map((opt) => {
                    const on = tokens.includes(opt.value);
                    const excluded = tokens.includes(`-${opt.value}`);
                    return (
                      <button
                        key={opt.value}
                        className={`facet-option ${excluded ? "excluded" : ""}`}
                        onClick={() =>
                          onToggle([
                            { key: f.key, value: opt.value, mode: "include" },
                          ])
                        }
                      >
                        <span className={`tick ${excluded ? "minus" : ""}`}>
                          {on ? "✓" : excluded ? "−" : ""}
                        </span>
                        <span className="opt-label">
                          {opt.label ?? opt.value}
                        </span>
                        {opt.count != null && (
                          <span className="opt-count">{opt.count}</span>
                        )}
                        <span
                          className="opt-exclude"
                          title={`Hide ${opt.value}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            onToggle([
                              { key: f.key, value: opt.value, mode: "exclude" },
                            ]);
                          }}
                        >
                          −
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          );
        })}
        {dates && onDateChange && (
          <div className="facet">
            <button
              className={`facet-btn f-date ${dateChips.length ? "active" : ""}`}
              onClick={() => setOpenMenu(openMenu === "date" ? null : "date")}
            >
              DATE
              {dateChips.length > 0 && ` (${dateChips.length})`} ▾
            </button>
            {openMenu === "date" && (
              <div className="facet-menu">
                {(["created", "updated"] as const).map((field) => (
                  <div key={field}>
                    <div className="menu-heading">{field}</div>
                    {DATE_WINDOWS.map((w) => {
                      const on = dates[field] === w.key;
                      return (
                        <button
                          key={w.key}
                          className="facet-option"
                          onClick={() => onDateChange(field, on ? "" : w.key)}
                        >
                          <span className="tick">{on ? "✓" : ""}</span>
                          <span className="opt-label">{w.label}</span>
                        </button>
                      );
                    })}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
        {children}
        {anyFilters && (
          <button className="clear-filters" onClick={onClearAll}>
            clear all ×
          </button>
        )}
        <span style={{ flex: 1 }} />
        {trailing}
      </div>

      {(activeChips.length > 0 ||
        dateChips.length > 0 ||
        searchTerms.length > 0) && (
        <div className="filter-bar">
          {activeChips.map(({ facet, value, excluded }) => (
            <span
              key={`${facet}:${excluded ? "-" : ""}${value}`}
              className={`chip c-${facet} ${excluded ? "excluded" : ""}`}
            >
              <span style={{ opacity: 0.7 }}>{excluded ? "−" : "+"}</span>
              {value}
              <button
                onClick={() =>
                  onToggle([
                    {
                      key: facet,
                      value,
                      mode: excluded ? "exclude" : "include",
                    },
                  ])
                }
              >
                ×
              </button>
            </span>
          ))}
          {dateChips.map((field) => (
            <span key={field} className="chip c-date">
              {field} · {dateWindowLabel(dates?.[field] ?? "")}
              <button onClick={() => onDateChange?.(field, "")}>×</button>
            </span>
          ))}
          {searchTerms.map((term, i) => {
            const excluded = term.startsWith("-") && term.length > 1;
            const text = excluded ? term.slice(1) : term;
            return (
              <span
                key={`q-${i}-${term}`}
                className={`chip c-search ${excluded ? "excluded" : ""}`}
              >
                <button
                  title={excluded ? "flip to include" : "flip to exclude"}
                  onClick={() =>
                    rewriteSearch(
                      searchTerms.map((t, j) =>
                        j === i ? (excluded ? text : `-${text}`) : t,
                      ),
                    )
                  }
                >
                  {excluded ? "−" : "+"}
                </button>
                {text}
                <button
                  onClick={() =>
                    rewriteSearch(searchTerms.filter((_, j) => j !== i))
                  }
                >
                  ×
                </button>
              </span>
            );
          })}
        </div>
      )}
    </div>
  );
}
