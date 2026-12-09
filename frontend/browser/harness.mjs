import path from "node:path";
import { pathToFileURL } from "node:url";

const harnessDir = process.env.BITWING_PLAYWRIGHT_HARNESS;
if (!harnessDir) {
  throw new Error(
    "Set BITWING_PLAYWRIGHT_HARNESS to a Playwright harness directory. See CONTRIBUTING.md for the required interface.",
  );
}
export const harness = await import(
  pathToFileURL(path.resolve(harnessDir, "lib", "browser.js")).href
);
