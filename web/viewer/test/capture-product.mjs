// Capture public pages of a disposable, real Compose stack; never log in.
import { chromium } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [confirmation, demoTitle, mode, ...extra] = process.argv.slice(2);
if (confirmation !== "--demo-only" || !demoTitle?.trim() ||
    (mode !== undefined && mode !== "--smoke") || extra.length) {
  throw new Error('Usage: node test/capture-product.mjs --demo-only "Demo channel title" [--smoke]');
}
const origin = mode === "--smoke" ? "http://127.0.0.1:18080" : "http://127.0.0.1:8080";
function git(...args) {
  return execFileSync("git", args, { encoding: "utf8" }).trimEnd();
}
const checkoutCommit = git("rev-parse", "HEAD");
// The canonical stack rewrites this tracked file at startup. Never read or
// record its contents. A staged change or any other dirty path still fails.
const status = git("status", "--porcelain=v1", "--untracked-files=all");
const generatedConfigChanged = status === " M deploy/ome/Server.generated.xml";
if (status && !generatedConfigChanged) {
  throw new Error("Use a clean checkout for product capture.");
}
const captures = [
  { file: "viewer-home.png", path: "/viewer", width: 1600, height: 1000, selector: ".home-hero:visible" },
  { file: "live-directory.png", path: "/viewer/browse", width: 1600, height: 1000, selector: ".browse-controls" },
  { file: "viewer-mobile.png", path: "/viewer", width: 390, height: 844, selector: ".home-hero:visible" },
  { file: "live-directory-mobile.png", path: "/viewer/browse", width: 390, height: 844, selector: ".browse-controls" },
];
const browser = await chromium.launch();
const results = [];
try {
  for (const capture of captures) {
    const context = await browser.newContext({
      viewport: { width: capture.width, height: capture.height },
      deviceScaleFactor: 1,
      isMobile: capture.width < 500,
      hasTouch: capture.width < 500,
      locale: "en-US",
      colorScheme: "light",
      reducedMotion: "reduce",
      serviceWorkers: "block",
    });
    try {
      // Prevent remote content and authenticated browser profiles from entering the capture.
      await context.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.origin === origin) await route.continue();
        else await route.abort();
      });
      const page = await context.newPage();
      const errors = [];
      page.on("pageerror", (error) => errors.push(error));
      const response = await page.goto(origin + capture.path, { waitUntil: "domcontentloaded", timeout: 30000 });
      if (!response?.ok() || new URL(page.url()).origin !== origin) {
        throw new Error("Expected a successful local viewer response: " + capture.path);
      }
      await page.locator(capture.selector).first().waitFor({ state: "visible", timeout: 20000 });
      // The server starts in dark mode. Wait for the viewer to read the
      // browser preference and apply its theme before measuring the layout.
      await page.locator('body[data-theme="light"]').waitFor({ timeout: 20000 });
      const title = page.getByRole("heading", { name: demoTitle, exact: true }).first();
      await title.waitFor({ state: "visible", timeout: 20000 });
      if (await page.locator(".state-panel--error:visible").count()) {
        throw new Error("Resolve viewer errors before capture.");
      }
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      const image = await page.screenshot({ animations: "disabled", caret: "hide", timeout: 20000 });
      if (errors.length) throw new Error("Browser error during " + capture.file + "; inspect locally.");
      results.push({ capture, image });
    } finally {
      await context.close();
    }
  }
} finally {
  await browser.close();
}
// Publish nothing automatically, and write only after all four pages succeeded.
const output = await mkdtemp(join(tmpdir(), "bitriver-product-capture-"));
const manifest = {
  schema: 1,
  checkoutCommit,
  generatedConfigChanged,
  origin,
  capturedAt: new Date().toISOString(),
  browser: "Chromium " + browser.version(),
  source: "operator-confirmed disposable local stack; served revision not independently verified",
  reviewRequired: true,
  files: [],
};
for (const { capture, image } of results) {
  await writeFile(join(output, capture.file), image, { flag: "wx" });
  manifest.files.push({
    ...capture,
    sha256: createHash("sha256").update(image).digest("hex"),
  });
}
await writeFile(join(output, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n", { flag: "wx" });
process.stdout.write("Review local captures before publishing: " + output + "\n");
