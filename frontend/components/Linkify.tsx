import Link from "next/link";
import { Fragment, type ReactNode } from "react";

// Word-bounded so prose like "blocks BW-9" linkifies without swallowing the
// surrounding text.
const REF = /\b([A-Z][A-Z0-9]*-\d+)\b/g;

function hrefFor(ref: string): string {
  return ref.startsWith("G-") ? `/groups#${ref}` : `/tasks/${ref}`;
}

// Only the two key shapes the ledger mints link, so an arbitrary
// uppercase-dash-number token in prose ("HTTP-2") stays plain text.
function shouldLink(ref: string): boolean {
  return ref.startsWith("BW-") || ref.startsWith("G-");
}

/**
 * Linkify renders plain text with every ticket (BW-n) and group (G-n) reference
 * turned into a link to its page.
 *
 *   <Linkify>blocks BW-9, see G-3</Linkify>
 */
export function Linkify({ children }: { children: string }): ReactNode {
  const text = children ?? "";
  const parts: ReactNode[] = [];
  let last = 0;
  let i = 0;
  for (const m of text.matchAll(REF)) {
    const ref = m[0];
    const start = m.index ?? 0;
    if (!shouldLink(ref)) continue;
    if (start > last) {
      parts.push(<Fragment key={i++}>{text.slice(last, start)}</Fragment>);
    }
    parts.push(
      <Link key={i++} href={hrefFor(ref)} className="ref-link">
        {ref}
      </Link>,
    );
    last = start + ref.length;
  }
  if (last < text.length) {
    parts.push(<Fragment key={i++}>{text.slice(last)}</Fragment>);
  }
  return <>{parts}</>;
}
