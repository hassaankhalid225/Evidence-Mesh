// Plain-language definitions of the terms the dashboard uses. Shown on the Getting started page
// and in the inline help buttons, so the two never disagree. Wording follows
// docs/methodology/METHODOLOGY.md: test results and validation evidence, never more than that.

export type TermId =
  | "run"
  | "verdict"
  | "drift"
  | "driftStatus"
  | "signature"
  | "fingerprint"
  | "ledger"
  | "gap"
  | "evidencePack"
  | "verifier"
  | "periodPack"
  | "providerChange";

export interface Term {
  id: TermId;
  term: string;
  /** One or two sentences, shown in the inline help. */
  short: string;
  /** More detail, shown on the Getting started page. */
  more?: string;
}

export const GLOSSARY: Record<TermId, Term> = {
  run: {
    id: "run",
    term: "Run",
    short:
      "One test of one stream: seed known items into a test tenant, collect them through the provider's official API, and compare what came back with what was planted.",
    more: "Each run has a signed, time-stamped manifest and is recorded in the drift ledger. A stream is one provider, evidence type, fixture and collection recipe.",
  },
  verdict: {
    id: "verdict",
    term: "Verdict",
    short:
      "The result of a run, decided only by fixed, versioned rules: PASS, WARN, FAIL, INCONCLUSIVE or SEED_INCOMPLETE. No machine-learning model decides it.",
    more: "PASS: every expected item came back with its meaning. WARN: only minor, structural or cosmetic findings. FAIL: an item was missing or changed meaning (a major finding not covered by a documented limitation). INCONCLUSIVE: FAIL conditions during throttling or server errors; the run is repeated. SEED_INCOMPLETE: the planted items could not be proven intact, so no PASS, WARN or FAIL is given.",
  },
  drift: {
    id: "drift",
    term: "Drift issue",
    short:
      "A finding that appears in a stream's runs and was not there before: drift detected in how the provider returns evidence. It is tracked until it goes away.",
    more: "Each issue is one finding signature on one stream. Its history is replayed from the ledger on every request, so it cannot be edited.",
  },
  driftStatus: {
    id: "driftStatus",
    term: "Drift status",
    short:
      "Suspected when a finding first appears, confirmed when it repeats, resolved when it disappears, flaky when it keeps coming and going.",
  },
  signature: {
    id: "signature",
    term: "Finding signature",
    short:
      "A stable identifier of a finding (rule plus what it is about), so the same problem in two runs is recognised as the same issue.",
  },
  fingerprint: {
    id: "fingerprint",
    term: "Configuration fingerprint",
    short:
      "A hash of everything on our side that could change a result: engine build, rule set, collection recipe, API versions and tenant settings.",
    more: "Compare runs shows which part changed between two runs, so a drift caused by our own configuration is not blamed on the provider. The offline verifier recomputes it.",
  },
  ledger: {
    id: "ledger",
    term: "Drift ledger",
    short:
      "The append-only, hash-chained record of every run and drift event. The server verifies all of it on every request and shows nothing if it does not verify.",
  },
  gap: {
    id: "gap",
    term: "Gap",
    short:
      "A scheduled slot with no run (the scheduler was down, the previous run had not finished, or the run failed). Gaps are recorded so missing days stay visible.",
  },
  evidencePack: {
    id: "evidencePack",
    term: "Validation evidence pack",
    short:
      "A ZIP file with a run's signed manifest, findings and supporting files, for your method-validation records. Anyone can check it offline.",
  },
  verifier: {
    id: "verifier",
    term: "Verifier check",
    short:
      "The checks of the offline verifier (emverify): plan and manifest signatures, RFC 3161 time-stamps, the hashes of every file, the results recomputed independently and the configuration fingerprint. The run page shows them, computed by the server.",
    more: "To check a pack yourself, download it and run emverify with the publisher key and the time-stamp authority root. It needs no network and no account.",
  },
  periodPack: {
    id: "periodPack",
    term: "Period pack",
    short:
      "Validation evidence for a period (for example a quarter) and chosen streams: every run of the period (none can be left out), its drift events, gaps and open issues.",
    more: "The pack is built with emctl bundle; this dashboard previews what it would contain and shows the exact commands.",
  },
  providerChange: {
    id: "providerChange",
    term: "Provider change",
    short:
      "What a provider published about its API (changelog items, API description differences). A drift candidate is something for a person to read, not a finding.",
  },
};

export const GLOSSARY_ORDER: TermId[] = [
  "run",
  "verdict",
  "drift",
  "driftStatus",
  "signature",
  "fingerprint",
  "ledger",
  "gap",
  "evidencePack",
  "verifier",
  "periodPack",
  "providerChange",
];
