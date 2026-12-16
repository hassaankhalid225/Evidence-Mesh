// Checks the production build (npm run build → ../internal/webui/dist) for the size budget of
// the code every visitor downloads first: the entry chunk that index.html loads. Pages are
// separate chunks loaded on first use (src/router.tsx, lazyRouteComponent), so the entry chunk
// holds the shell, the libraries and the API client only.
//
//   node scripts/check-bundle.mjs     (part of npm run check, after the build)
//
// Fails when index.html loads no module script or more than one, when the entry chunk is over
// the budget (Vite's own warning limit: 500 kB, 1 kB = 1000 bytes as Vite reports it), or when
// no page chunk was split off (a static import of a page would put it back into the entry chunk).
import { readFile, readdir, stat } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import path from "node:path";

const BUDGET_BYTES = 500_000;
const dist = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../internal/webui/dist");

const html = await readFile(path.join(dist, "index.html"), "utf8");
const entries = [...html.matchAll(/<script type="module"[^>]*\ssrc="\/(assets\/[^"]+\.js)"/g)].map((m) => m[1]);
if (entries.length !== 1) {
  console.error(`index.html loads ${entries.length} module scripts, want exactly 1 entry chunk`);
  process.exit(1);
}
const entry = entries[0];
const size = (await stat(path.join(dist, entry))).size;
const chunks = (await readdir(path.join(dist, "assets"))).filter((f) => f.endsWith(".js") && `assets/${f}` !== entry);
const kb = (n) => `${(n / 1000).toFixed(2)} kB`;
console.log(`entry chunk ${entry}: ${kb(size)} (budget ${kb(BUDGET_BYTES)}); ${chunks.length} lazily loaded chunks`);
let failed = false;
if (size > BUDGET_BYTES) {
  console.error(`the entry chunk is over the budget by ${kb(size - BUDGET_BYTES)}; load more code lazily`);
  failed = true;
}
for (const page of ["Overview", "Runs", "Drift", "DriftIssue", "Gaps", "Packs", "Settings"]) {
  if (!chunks.some((f) => f.startsWith(`${page}-`))) {
    console.error(`no lazily loaded chunk for the ${page} page: is it imported statically somewhere?`);
    failed = true;
  }
}
process.exit(failed ? 1 : 0);
