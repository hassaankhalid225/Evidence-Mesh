import { describe, expect, it } from "vitest";
import { canonicalJSON, diffLines, jsonLines, sideBySide, type DiffOp } from "./diff";

const show = (ops: DiffOp[]) => ops.map((o) => ({ same: " ", del: "-", add: "+" })[o.kind] + o.text);

describe("canonicalJSON", () => {
  it("sorts object keys at every depth and keeps array order", () => {
    expect(canonicalJSON({ b: 1, a: { d: [3, { z: 1, y: 2 }], c: null } })).toBe(
      [
        "{",
        '  "a": {',
        '    "c": null,',
        '    "d": [',
        "      3,",
        "      {",
        '        "y": 2,',
        '        "z": 1',
        "      }",
        "    ]",
        "  },",
        '  "b": 1',
        "}",
      ].join("\n"),
    );
  });
  it("gives the same text for the same value whatever the key order", () => {
    expect(canonicalJSON({ x: 1, y: [1, 2] })).toBe(canonicalJSON({ y: [1, 2], x: 1 }));
  });
  it("has no lines for a missing record", () => {
    expect(jsonLines(null)).toEqual([]);
    expect(jsonLines(undefined)).toEqual([]);
    expect(jsonLines({})).toEqual(["{}"]);
  });
});

describe("diffLines", () => {
  it("keeps unchanged lines aligned and marks changed ones", () => {
    expect(show(diffLines(["a", "b", "c", "d"], ["a", "x", "c", "d", "e"]))).toEqual([
      " a",
      "-b",
      "+x",
      " c",
      " d",
      "+e",
    ]);
  });
  it("handles empty sides", () => {
    expect(show(diffLines([], ["a"]))).toEqual(["+a"]);
    expect(show(diffLines(["a"], []))).toEqual(["-a"]);
    expect(diffLines([], [])).toEqual([]);
  });
  it("reports no change for equal inputs", () => {
    expect(diffLines(["a", "b"], ["a", "b"]).every((o) => o.kind === "same")).toBe(true);
  });
  it("is deterministic and minimal on repeated lines", () => {
    const a = ["x", "y", "x", "y"];
    const b = ["y", "x", "y", "x"];
    const first = show(diffLines(a, b));
    expect(show(diffLines(a, b))).toEqual(first);
    expect(first.filter((l) => l.startsWith(" "))).toHaveLength(3);
    // Applying the diff gives back both sides.
    expect(first.filter((l) => !l.startsWith("+")).map((l) => l.slice(1))).toEqual(a);
    expect(first.filter((l) => !l.startsWith("-")).map((l) => l.slice(1))).toEqual(b);
  });
  it("finds the edit-flag change between two records", () => {
    const before = jsonLines({ kind: "chat.message", edited: true, fields: { text: "hi" } });
    const after = jsonLines({ kind: "chat.message", edited: false, fields: { text: "hi" } });
    expect(show(diffLines(before, after)).filter((l) => !l.startsWith(" "))).toEqual([
      '-  "edited": true,',
      '+  "edited": false,',
    ]);
  });
});

describe("sideBySide", () => {
  it("pairs removed and added blocks row by row with line numbers per side", () => {
    const rows = sideBySide(diffLines(["a", "b", "c"], ["a", "x", "y", "c"]));
    expect(rows).toEqual([
      { left: { line: 1, text: "a", kind: "same" }, right: { line: 1, text: "a", kind: "same" } },
      { left: { line: 2, text: "b", kind: "del" }, right: { line: 2, text: "x", kind: "add" } },
      { left: null, right: { line: 3, text: "y", kind: "add" } },
      { left: { line: 3, text: "c", kind: "same" }, right: { line: 4, text: "c", kind: "same" } },
    ]);
  });
});
