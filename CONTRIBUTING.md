# Contributing

Set up the tools in [README.md](README.md) and work in a branch. Run the Go and
dashboard tests from the repository root. With Sparkwing installed, run
`sparkwing run pre-commit --route local` for the full gate. Xwing users can run
`xwing app commands` to list the equivalent tasks.

Use Conventional Commits and keep subjects within 72 characters. Update the
changelog, docs and surface snapshots when changing a public interface. See
[VERSIONING.md](VERSIONING.md) for migration guidance.

## Browser workflows

The dashboard unit tests run independently. The optional
`test:browser*` scripts require Chromium, Playwright, and a harness directory
selected by `BITWING_PLAYWRIGHT_HARNESS`. Its `lib/browser.js` module must export
`launchBrowser()`, `newSinks()`, `newInstrumentedPage(browser, viewport, sinks)`,
`contextOptions(viewport)`, and `attachListeners(page, sinks)`. The scripts
expect Playwright browser, page and context objects. The sinks collect
`pageErrors`, `failedRequests`, and `consoleMessages` for assertions. Run
`pnpm --dir frontend test:browser` for the queue workflow.
