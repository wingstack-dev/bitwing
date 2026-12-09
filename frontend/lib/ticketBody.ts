// The form must send an empty body for title-only tickets; the API validates text.
export const BODY_SCAFFOLD = `## Summary
<one or two plain sentences: what this is and why it matters>

## Background
<the context or problem that makes it needed>

## What
<the scope: what will change>

## Why
<the value: what it unlocks or fixes>
`;

/** Converts the untouched form template to a title-only ticket body. */
export function ticketCreateBody(body: string): string {
  const trimmed = body.trim();
  return trimmed === BODY_SCAFFOLD.trim() ? "" : trimmed;
}
