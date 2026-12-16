// Test-only API responses, shaped like real emserver output. Never imported by app code.
import type { components } from "../api/schema";

type S = components["schemas"];

export const RUN_FAIL = "run_47a10743ca87e8a731480e8e39cb0f63";
export const RUN_PASS = "run_29534eb2c90ae28fffe76b9efe39f2dd";

export const ledger: S["LedgerState"] = {
  verified: true,
  entries: 15,
  headHash: "7d72ca3aeaaf5e0c2bd45b39fdcc0591e2c1ec00d7e5ecdaee58417a6f701d8b",
  sha256: "3899486811ef5cd7897cbd7c9427444b33c52dd0929ed1813cc574a92311b95c",
  policy: { confirmations: 2, flakyWindow: 10, flakyFlips: 3 },
};

export const streams: S["StreamList"] = {
  ledger,
  streams: [
    {
      stream: "sim/chat/sim-chat-core/sim-list-all",
      runs: 5,
      pass: 2,
      warn: 0,
      fail: 3,
      inconclusive: 0,
      firstRunAt: "2026-12-15T22:51:58Z",
      lastRun: { runId: RUN_FAIL, at: "2026-12-15T22:51:59Z", verdict: "FAIL" },
      lastPass: { runId: RUN_PASS, at: "2026-12-15T22:51:58Z", verdict: "PASS" },
      openIssues: 1,
      gapSlots: 2,
    },
    {
      stream: "sim/mail/sim-mail-core/sim-list-all",
      runs: 5,
      pass: 5,
      warn: 0,
      fail: 0,
      inconclusive: 0,
      firstRunAt: "2026-12-15T22:51:58Z",
      lastRun: { runId: RUN_PASS, at: "2026-12-15T22:51:59Z", verdict: "PASS" },
      lastPass: { runId: RUN_PASS, at: "2026-12-15T22:51:59Z", verdict: "PASS" },
      openIssues: 0,
      gapSlots: 0,
    },
  ],
};

export const headsNone: S["HeadList"] = { ledger, published: false, consistent: true, heads: [] };

export const headsInconsistent: S["HeadList"] = {
  ledger,
  published: true,
  consistent: false,
  heads: [
    {
      line: 1,
      entries: 9,
      headHash: "1111111111111111111111111111111111111111111111111111111111111111",
      issuedAt: "2026-12-14T09:00:00Z",
      timestampedAt: "2026-12-14T09:00:01Z",
      keyId: "c637e8355870a8ef",
      inLedger: false,
      detail: "ledger entry 9 has a different hash",
    },
  ],
};

const failRun: S["RunSummary"] = {
  runId: RUN_FAIL,
  seq: 12,
  stream: "sim/chat/sim-chat-core/sim-list-all",
  at: "2026-12-15T22:51:59Z",
  verdict: "FAIL",
  manifestSha256: "0fe8fbf76938fc5d0dab6dcff735c9fe595fb959c827af0df0545148edec0998",
  driftSignatures: 1,
  driftEvents: 1,
};

export const runs: S["RunList"] = {
  ledger,
  runs: [failRun],
  nextCursor: "MjAyNi0xMi0xNVQyMjo1MTo1OVp8cnVu",
};

export function runDetail(ok = true): S["RunDetail"] {
  return {
    ledger,
    run: failRun,
    pack: {
      present: true,
      manifestSha256: "0fe8fbf76938fc5d0dab6dcff735c9fe595fb959c827af0df0545148edec0998",
      matchesLedger: true,
    },
    manifest: {
      schema: "https://evidencemesh.io/schemas/run-manifest/v1",
      runId: RUN_FAIL,
      provider: "sim",
      evidenceType: "chat",
      tenant: "demo-tenant",
      fixture: { name: "sim-chat-core", version: "1.0.0" },
      recipe: "sim-list-all",
      ruleSet: "rs-1.0.0",
      engineVersion: "dev",
      collectorVersion: "sim/dev",
      collectionStarted: "2026-12-15T22:51:59.253233714Z",
      collectionEnded: "2026-12-15T22:51:59.255289449Z",
      counts: { expectedItems: 65, collectedItems: 65, matchedItems: 65, requests: 7, captures: 81 },
      verdict: "FAIL",
      findings: 1,
      findingsByRule: [{ rule: "COMP-004", count: 1 }],
      resultHash: "3c2b50bef75c482c96f0881e1c591613c4f6698af79d13e63d51dd176cbc4380",
      configurationFingerprint: "c51a210befb1172ff1978d69b58ec4130eb9c0fae0a81fa7ecc622a202462f43",
      tsa: "local-development-tsa",
      wording: "Objective test results for use in the recipient's own method validation or verification.",
    },
    verification: {
      ok,
      planTime: "2026-12-15T22:51:59Z",
      manifestTime: "2026-12-15T22:51:59Z",
      recomputedVerdict: "FAIL",
      checks: [
        { id: "V01", title: "Publisher key", ok: true, warning: false, detail: "1 independently supplied key(s)" },
        { id: "V04", title: "TSA trust", ok: true, warning: true, detail: "TSA root taken from the pack" },
        {
          id: "V12",
          title: "Record hashes",
          ok,
          warning: false,
          detail: ok ? "81 captures match" : "collection.json: hash mismatch",
        },
      ],
    },
    trust: { publisherKey: "store", tsaRoot: "store", keyHistory: "pack" },
  };
}

export const issues: S["DriftIssueList"] = {
  ledger,
  issues: [
    {
      stream: "sim/chat/sim-chat-core/sim-list-all",
      signature: "COMP-004|general|m-reacted|r-thumbs|",
      rule: "COMP-004",
      status: "suspected",
      firstSeen: RUN_FAIL,
      lastSeen: RUN_FAIL,
      confirmedIn: "",
      consecutive: 1,
      window: [false, true],
    },
  ],
  nextCursor: null,
};

export const events: S["DriftEventList"] = {
  ledger,
  events: [
    {
      seq: 12,
      stream: "sim/chat/sim-chat-core/sim-list-all",
      signature: "COMP-004|general|m-reacted|r-thumbs|",
      rule: "COMP-004",
      from: "",
      to: "suspected",
      runId: RUN_FAIL,
      at: "2026-12-15T22:51:59Z",
      configChanged: [],
    },
  ],
  nextCursor: null,
};

export const gaps: S["GapList"] = {
  ledger,
  gaps: [
    {
      seq: 5,
      stream: "sim/chat/sim-chat-core/sim-list-all",
      recordedAt: "2026-12-02T09:00:05Z",
      from: "2026-12-01T21:00:00Z",
      to: "2026-12-02T09:00:00Z",
      slots: 2,
      reason: "missed",
      detail: "",
    },
  ],
  nextCursor: null,
};

export const changes: S["ChangeList"] = {
  log: { verified: true, entries: 2, headHash: "ab".repeat(32) },
  changes: [
    {
      seq: 1,
      id: "a8d4cc7921b91feb6b8924a0",
      source: "gmail-release-notes",
      providers: ["gmail"],
      kind: "feed-item",
      title: "Harmless entry",
      link: "javascript:alert(1)",
      candidate: ['mentions "breaking"'],
      observedAt: "2026-12-15T22:30:57Z",
    },
  ],
  nextBefore: 1,
};

export const problem = (name: string, status: number, detail: string) => ({
  type: `https://evidencemesh.io/problems/${name}`,
  title: status === 503 ? "Service Unavailable" : "Error",
  status,
  detail,
});

export const weekly: S["WeeklyReport"] = {
  schema: "https://evidencemesh.io/schemas/weekly-drift-report/v1",
  week: "2026-W51",
  from: "2026-12-14T00:00:00Z",
  to: "2026-12-21T00:00:00Z",
  note: "Test results from repeated known-answer testing (test note).",
  statusRules: [
    "not-tested: the stream had no run in the week.",
    "drift-detected: a drift issue was confirmed or flaky.",
  ],
  ledger: { entries: 24, headHash: "bb".repeat(32) },
  summary: { streams: 1, driftDetected: 1, underConfirmation: 0, pass: 0, inconclusive: 0, notTested: 0 },
  streams: [
    {
      stream: "sim/chat/sim-chat-core/sim-list-all",
      provider: "sim",
      status: "drift-detected",
      runs: 7,
      verdicts: { FAIL: 3, PASS: 4 },
      lastRun: { runId: RUN_FAIL, at: "2026-12-15T23:02:15Z", verdict: "FAIL" },
      gapSlots: 2,
      gaps: [{ from: "2026-12-17T09:00:00Z", to: "2026-12-18T09:00:00Z", slots: 2, reason: "missed" }],
      events: [
        {
          stream: "sim/chat/sim-chat-core/sim-list-all",
          signature: "MEAN-002|general|m-edited||edited",
          rule: "MEAN-002",
          from: "suspected",
          to: "confirmed",
          runId: RUN_FAIL,
          at: "2026-12-15T22:51:58Z",
        },
      ],
      openIssues: [
        { signature: "MEAN-002|general|m-edited||edited", rule: "MEAN-002", status: "confirmed", firstSeen: RUN_FAIL },
      ],
    },
  ],
  providerChanges: [],
  changeWatcher: false,
};
