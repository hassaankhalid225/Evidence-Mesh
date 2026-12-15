// Wording rules (CLAUDE.md rule 6, PRD "Wording rules"): the UI shows test results and validation
// evidence; it never claims a method is valid or that evidence is admissible.
import { readdirSync, readFileSync, statSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const FORBIDDEN = [
  /court[- ]approved/i,
  /court[- ]ready/i,
  /\badmissible\b/i,
  /\bcertified\b/i,
  /\bcertificate\b/i,
  /validated method/i,
  /\bguarantee(d|s)?\b/i,
  /\bdefensible\b/i,
  /\baccredited\b/i,
  /AI[- ]verified/i,
  /ML[- ]detected/i,
];

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = path.join(dir, name);
    if (statSync(p).isDirectory()) return files(p);
    return /\.(tsx?|html|js|css)$/.test(name) && !name.endsWith(".test.ts") && !name.endsWith(".d.ts") ? [p] : [];
  });
}

describe("wording rules", () => {
  it("shipped UI text uses none of the forbidden terms", () => {
    const targets = [
      ...files(path.join(root, "src")),
      path.join(root, "index.html"),
      ...files(path.join(root, "public")),
    ];
    const hits: string[] = [];
    for (const f of targets) {
      const text = readFileSync(f, "utf8");
      for (const re of FORBIDDEN) {
        if (re.test(text)) hits.push(`${path.relative(root, f)}: ${re}`);
      }
    }
    expect(hits).toEqual([]);
  });
});
