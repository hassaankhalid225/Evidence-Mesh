import { describe, expect, it } from "vitest";
import {
  compareFingerprints,
  componentValueDiff,
  detailLines,
  type FingerprintComponentInput as C,
} from "./fingerprint";

const h = (c: string) => c.repeat(64);
const comp = (name: string, sha: string, detail?: unknown): C =>
  detail === undefined
    ? { name, sha256: h(sha), described: false, detail: null }
    : { name, sha256: h(sha), described: true, detail };

const base: C[] = [
  comp("engine", "1", { engine: "dev", go: "go1.24.4" }),
  comp("ruleSet", "2", "rs-1.4.0"),
  comp("recipe", "3", { name: "sim-list-all", pageSize: 25 }),
  comp("api", "4", {}),
];

describe("compareFingerprints", () => {
  it("identical runs: every component the same, nothing differs", () => {
    const r = compareFingerprints(base, [...base].reverse());
    expect(r.identical).toBe(true);
    expect(r.differing).toEqual([]);
    expect(r.components.map((c) => [c.name, c.status])).toEqual([
      ["api", "same"],
      ["engine", "same"],
      ["recipe", "same"],
      ["ruleSet", "same"],
    ]);
  });

  it("both runs without components are identical (nothing to compare)", () => {
    expect(compareFingerprints([], [])).toEqual({ components: [], differing: [], identical: true });
  });

  it("a changed hash is a changed component, whatever the detail says", () => {
    const b = base.map((c) => (c.name === "ruleSet" ? comp("ruleSet", "9", "rs-1.3.0") : c));
    const r = compareFingerprints(base, b);
    expect(r.identical).toBe(false);
    expect(r.differing).toEqual(["ruleSet"]);
    const rs = r.components.find((c) => c.name === "ruleSet");
    expect(rs?.status).toBe("changed");
    expect(rs?.a?.detail).toBe("rs-1.4.0");
    expect(rs?.b?.detail).toBe("rs-1.3.0");
  });

  it("a component absent from one run is reported on its side, in both directions", () => {
    const withScopes = [...base, comp("scopes", "5", { granted: {} })];
    const ab = compareFingerprints(withScopes, base);
    expect(ab.differing).toEqual(["scopes"]);
    expect(ab.components.find((c) => c.name === "scopes")).toMatchObject({ status: "only-a", b: null });
    const ba = compareFingerprints(base, withScopes);
    expect(ba.components.find((c) => c.name === "scopes")).toMatchObject({ status: "only-b", a: null });
    expect(ba.identical).toBe(false);
  });

  it("an unknown, undescribed component is compared by name and hash like any other", () => {
    const a = [...base, comp("buildDigest", "a")];
    const same = compareFingerprints(a, [...base, comp("buildDigest", "a")]);
    expect(same.identical).toBe(true);
    const changed = compareFingerprints(a, [...base, comp("buildDigest", "b")]);
    expect(changed.differing).toEqual(["buildDigest"]);
    expect(changed.components.map((c) => c.name)).toEqual(["api", "buildDigest", "engine", "recipe", "ruleSet"]);
    expect(changed.components[1]).toMatchObject({ name: "buildDigest", status: "changed" });
  });

  it("is deterministic and symmetric in which components differ", () => {
    const b = [comp("engine", "7", { engine: "v2", go: "go1.24.4" }), comp("tsa", "8"), ...base.slice(1)];
    const x = compareFingerprints(base, b);
    expect(compareFingerprints(base, b)).toEqual(x);
    expect(compareFingerprints(b, base).differing).toEqual(x.differing);
    expect(x.differing).toEqual(["engine", "tsa"]);
  });

  it("keeps the first of a repeated name", () => {
    const r = compareFingerprints([comp("engine", "1", "x"), comp("engine", "2", "y")], [comp("engine", "1", "x")]);
    expect(r.identical).toBe(true);
  });
});

describe("componentValueDiff", () => {
  it("shows the changed lines of two described values side by side", () => {
    const b = base.map((c) => (c.name === "recipe" ? comp("recipe", "6", { name: "sim-list-all", pageSize: 50 }) : c));
    const rc = compareFingerprints(base, b).components.find((c) => c.name === "recipe");
    if (!rc) throw new Error("no recipe");
    const rows = componentValueDiff(rc);
    expect(rows?.filter((r) => r.left?.kind === "del").map((r) => r.left?.text)).toEqual(['  "pageSize": 25']);
    expect(rows?.filter((r) => r.right?.kind === "add").map((r) => r.right?.text)).toEqual(['  "pageSize": 50']);
  });

  it("a component in one run only: its value on its side, nothing on the other", () => {
    const rc = compareFingerprints(base, [...base, comp("scopes", "5", { provider: "sim" })]).components.find(
      (c) => c.name === "scopes",
    );
    if (!rc) throw new Error("no scopes");
    const rows = componentValueDiff(rc) ?? [];
    expect(rows.every((r) => r.left === null && r.right?.kind === "add")).toBe(true);
    expect(rows.map((r) => r.right?.text)).toEqual(["{", '  "provider": "sim"', "}"]);
  });

  it("null when a side has only a hash, and for an unchanged component", () => {
    const changed = compareFingerprints([comp("buildDigest", "a")], [comp("buildDigest", "b", "sha256:abc")]);
    expect(componentValueDiff(changed.components[0] as never)).toBeNull();
    const same = compareFingerprints(base, base).components[0];
    expect(same && componentValueDiff(same)).toBeNull();
  });

  it("a described null value is shown as null, not as missing", () => {
    expect(detailLines({ name: "normalizers", sha256: h("1"), described: true, detail: null })).toEqual(["null"]);
    expect(detailLines(null)).toEqual([]);
    expect(detailLines(comp("x", "1"))).toBeNull();
  });
});
