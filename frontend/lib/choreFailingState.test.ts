import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const listPage = readFileSync(
  new URL("../app/chores/page.tsx", import.meta.url),
  "utf8",
);
const detailPage = readFileSync(
  new URL("../app/chores/[name]/page.tsx", import.meta.url),
  "utf8",
);
const needsYou = readFileSync(
  new URL("../components/NeedsYou.tsx", import.meta.url),
  "utf8",
);

// An explicit outcome is the authoritative health fact, never a clock
// comparison against the last attempt.
test("the chores pages derive failing state from the settled outcome", () => {
  for (const source of [listPage, detailPage]) {
    assert.match(source, /function isFailing\(chore: Chore\): boolean/);
    assert.match(
      source,
      /chore\.last_outcome === "failed" \|\|\s*chore\.last_outcome === "could_not_run"/,
    );
    assert.doesNotMatch(source, /new Date\(.*last_attempt\)/);
  }
});

test("the chores pages mark a failing chore", () => {
  assert.match(
    listPage,
    /isFailing\(chore\) && \(\s*<span className="badge failed">failing<\/span>/,
  );
  assert.match(
    detailPage,
    /failing since <TimeAgo iso=\{chore\.last_attempt\}/,
  );
});

// Dueness depends on the retry floor and active-run state, so only the server
// can decide it truthfully; the list page asks the ledger rather than recompute.
test("the chores list consumes server-authoritative dueness", () => {
  assert.match(listPage, /getChores\(true\)/);
  assert.doesNotMatch(listPage, /Date\.now|cadenceMs/);
});

// A chore escalation is not answerable from the dashboard, so the row states
// the command rather than offering a control that cannot repair an executor.
test("the needs-you inbox renders chore-scoped rows", () => {
  assert.match(needsYou, /item\.chore \? \(/);
  assert.match(needsYou, /chore:\{item\.chore\}/);
  assert.match(
    needsYou,
    /href=\{`\/chores\/\$\{encodeURIComponent\(item\.chore\)\}`\}/,
  );
  assert.match(
    needsYou,
    /if \(item\.chore \|\| item\.kind === "due" \|\| item\.kind === "stalled"\) \{\s*return <pre className="mono inbox-esc-cmd">\{item\.action\}<\/pre>;/,
  );
});

// A due row names its deadline in place of an age and offers the command, since
// only finishing, snoozing, or redating the ticket clears it.
test("the needs-you inbox renders due rows with their deadline", () => {
  assert.match(needsYou, /due: "blocked"/);
  assert.match(
    needsYou,
    /detailInHead \? \(\s*<span className="meta">\{item\.detail\}<\/span>/,
  );
});

// A stalled row links its workflow run, names the step and idle time in place of
// an age, and offers the command, since only moving the run clears it.
test("the needs-you inbox renders stalled workflow runs", () => {
  assert.match(needsYou, /stalled: "stale"/);
  assert.match(needsYou, /href=\{`\/workflows\/runs\/\$\{item\.run\}`\}/);
  assert.match(
    needsYou,
    /const detailInHead = item\.kind === "due" \|\| item\.kind === "stalled";/,
  );
});
