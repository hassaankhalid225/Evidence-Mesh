// Component-by-component comparison of two runs' configuration fingerprints (PRD FR-EVD-04), from
// the components each run's signed manifest records (GET /api/v1/runs/{runId},
// manifest.configurationComponents). It only displays differences: whether a run passed or failed
// comes from the server's rules, never from here.
//
// It is generic over components: a component name this app has never seen is compared by its hash
// like any other, and a component recorded for one run only (added to the engine later, or not
// applicable) is reported as present on one side.

import { canonicalJSON, diffLines, sideBySide, type DiffRow } from "./diff";

/** One recorded component (the API's FingerprintComponent). */
export interface FingerprintComponentInput {
  name: string;
  sha256: string;
  /** True when detail is the value the component hashes (the server checked the hash). */
  described: boolean;
  detail?: unknown;
}

/** same / changed: in both runs, with equal / different hashes; only-a / only-b: in one run only. */
export type ComponentStatus = "same" | "changed" | "only-a" | "only-b";

export interface ComponentComparison {
  name: string;
  status: ComponentStatus;
  a: FingerprintComponentInput | null;
  b: FingerprintComponentInput | null;
}

export interface FingerprintComparison {
  /** Every component of either run, sorted by name (UTF-16 code unit order). */
  components: ComponentComparison[];
  /** Names of the components whose status is not "same", sorted. */
  differing: string[];
  /** No component differs and neither run records a component the other lacks. */
  identical: boolean;
}

function byName(cs: readonly FingerprintComponentInput[]): Map<string, FingerprintComponentInput> {
  const m = new Map<string, FingerprintComponentInput>();
  for (const c of cs) if (!m.has(c.name)) m.set(c.name, c); // the server never repeats a name; keep the first
  return m;
}

const cmp = (x: string, y: string) => (x < y ? -1 : x > y ? 1 : 0);

/** Compares the fingerprint components of run A with those of run B. Deterministic. */
export function compareFingerprints(
  a: readonly FingerprintComponentInput[],
  b: readonly FingerprintComponentInput[],
): FingerprintComparison {
  const ma = byName(a);
  const mb = byName(b);
  const names = [...new Set([...ma.keys(), ...mb.keys()])].sort(cmp);
  const components = names.map((name): ComponentComparison => {
    const ca = ma.get(name) ?? null;
    const cb = mb.get(name) ?? null;
    let status: ComponentStatus;
    if (!ca) status = "only-b";
    else if (!cb) status = "only-a";
    else status = ca.sha256 === cb.sha256 ? "same" : "changed";
    return { name, status, a: ca, b: cb };
  });
  const differing = components.filter((c) => c.status !== "same").map((c) => c.name);
  return { components, differing, identical: differing.length === 0 };
}

/** Lines of a described component's value as canonical JSON; null when it is not described. */
export function detailLines(c: FingerprintComponentInput | null): string[] | null {
  if (!c) return [];
  if (!c.described) return null;
  return canonicalJSON(c.detail ?? null).split("\n");
}

/**
 * The side-by-side value diff of a differing component, or null when it cannot be shown: a side
 * that records the component without a readable value (only its hash is known). A side that does
 * not record the component at all contributes no lines.
 */
export function componentValueDiff(c: ComponentComparison): DiffRow[] | null {
  if (c.status === "same") return null;
  const la = detailLines(c.a);
  const lb = detailLines(c.b);
  if (la === null || lb === null) return null;
  return sideBySide(diffLines(la, lb));
}
