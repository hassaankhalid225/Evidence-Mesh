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
      lastPass: {
        runId: RUN_PASS,
        at: "2026-12-15T22:51:58Z",
        verdict: "PASS",
      },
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
      lastPass: {
        runId: RUN_PASS,
        at: "2026-12-15T22:51:59Z",
        verdict: "PASS",
      },
      openIssues: 0,
      gapSlots: 0,
    },
  ],
};

export const headsNone: S["HeadList"] = {
  ledger,
  published: false,
  consistent: true,
  heads: [],
};

export const headsInconsistent: S["HeadList"] = {
  ledger,
  published: true,
  consistent: false,
  heads: [
    {
      line: 1,
      entries: 9,
      headHash:
        "1111111111111111111111111111111111111111111111111111111111111111",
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
  manifestSha256:
    "0fe8fbf76938fc5d0dab6dcff735c9fe595fb959c827af0df0545148edec0998",
  driftSignatures: 1,
  driftEvents: 1,
};

export const runs: S["RunList"] = {
  ledger,
  runs: [failRun],
  nextCursor: "MjAyNi0xMi0xNVQyMjo1MTo1OVp8cnVu",
};

// Configuration fingerprint components of RUN_FAIL (A) and of RUN_PASS (B, see runDetailPass). The
// hashes are the SHA-256 of each detail's canonical JSON; buildDigest stands for a component this
// app does not know (only its hash is recorded).
const recipe = (pageSize: number) => ({
  name: "sim-list-all",
  provider: "sim",
  evidenceType: "chat",
  method: "list",
  pageSize,
  includeDeleted: true,
  includeHistory: true,
  downloadContent: true,
});
const engine = { engine: "dev", go: "go1.24.4" };
const environment = { arch: "amd64", os: "linux" };
const componentsA: S["FingerprintComponent"][] = [
  {
    name: "engine",
    sha256: "7949fcf82f39ad87e1717c4cf89b822c99a2f0dc2a6e37810e6731b4d64154e9",
    described: true,
    detail: engine,
  },
  {
    name: "ruleSet",
    sha256: "a7d5a523f2588d926361239427776501072d929731f7ac24d5f5a8b688c84747",
    described: true,
    detail: "rs-1.1.0",
  },
  {
    name: "recipe",
    sha256: "cb81d610dbaba20561e82b319d10730d1d2adb3279f5653766e55c5f3b04f078",
    described: true,
    detail: recipe(25),
  },
  {
    name: "environment",
    sha256: "6638d5dc6086bddd2e34c060303179776b28f08e5af57433e2660f24c747e04d",
    described: true,
    detail: environment,
  },
  {
    name: "buildDigest",
    sha256: "5e616f6135eb478ecd04b3d3df35b56e37d91c0b49cd0d12da304aaa36fc3ca3",
    described: false,
    detail: null,
  },
];
const componentsB: S["FingerprintComponent"][] = [
  {
    name: "engine",
    sha256: "7949fcf82f39ad87e1717c4cf89b822c99a2f0dc2a6e37810e6731b4d64154e9",
    described: true,
    detail: engine,
  },
  {
    name: "ruleSet",
    sha256: "61e96f2e08540a45a84c89e6f6415fa0c88684ae295dcba67589ea81c4ebe6e1",
    described: true,
    detail: "rs-1.2.0",
  },
  {
    name: "recipe",
    sha256: "c70c9c1a2786234121401e8eea503e489dc6032259e5b9319ff3e0906216636c",
    described: true,
    detail: recipe(50),
  },
  {
    name: "environment",
    sha256: "6638d5dc6086bddd2e34c060303179776b28f08e5af57433e2660f24c747e04d",
    described: true,
    detail: environment,
  },
  {
    name: "scopes",
    sha256: "279068b37230d0f79494f90c34289cfd8500ff4524dfc7d0d5f2388f247b8879",
    described: true,
    detail: {
      provider: "sim",
      manifest: "1",
      declared: { collect: ["sim.items.read"] },
      granted: { collect: ["sim.items.read"] },
    },
  },
  {
    name: "buildDigest",
    sha256: "7f8f5ab45be2cd8509fbf26e4da1aee509b1d85f8b0c2f3b968df749f5ce13d2",
    described: false,
    detail: null,
  },
];

export function runDetail(ok = true): S["RunDetail"] {
  return {
    ledger,
    run: failRun,
    pack: {
      present: true,
      manifestSha256:
        "0fe8fbf76938fc5d0dab6dcff735c9fe595fb959c827af0df0545148edec0998",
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
      ruleSet: "rs-1.1.0",
      engineVersion: "dev",
      collectorVersion: "sim/dev",
      collectionStarted: "2026-12-15T22:51:59.253233714Z",
      collectionEnded: "2026-12-15T22:51:59.255289449Z",
      counts: {
        expectedItems: 65,
        collectedItems: 65,
        matchedItems: 65,
        requests: 7,
        captures: 81,
      },
      verdict: "FAIL",
      findings: 1,
      findingsByRule: [{ rule: "COMP-004", count: 1 }],
      seedCheck: {
        method: "GET /api/items/{id}",
        items: 65,
        verified: 65,
        complete: true,
        missing: [],
        mismatched: [],
      },
      criteriaAssessment: {
        version: "ac-1.0.0",
        outcome: "not-all-met",
        criteria: 17,
        met: 16,
        notMet: 1,
        notAssessed: 0,
        notMetIds: ["AC-COMP-004"],
      },
      dualPath: null,
      resultHash:
        "3c2b50bef75c482c96f0881e1c591613c4f6698af79d13e63d51dd176cbc4380",
      configurationFingerprint:
        "75be91cecad12ae3de930f91c1135a2525cd76f433d6f3bae1c69674808500e3",
      configurationComponents: componentsA,
      build: null, // a pack sealed before build recording (PRD FR-EVD-04)
      tsaIdentity: null,
      tsa: "local-development-tsa",
      wording:
        "Objective test results for use in the recipient's own method validation or verification.",
    },
    verification: {
      ok,
      planTime: "2026-12-15T22:51:59Z",
      manifestTime: "2026-12-15T22:51:59Z",
      recomputedVerdict: "FAIL",
      checks: [
        {
          id: "V01",
          title: "Publisher key",
          ok: true,
          warning: false,
          detail: "1 independently supplied key(s)",
        },
        {
          id: "V04",
          title: "TSA trust",
          ok: true,
          warning: true,
          detail: "TSA root taken from the pack",
        },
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
    drift: [
      {
        signature: "COMP-004|general|m-reacted|r-thumbs|",
        rule: "COMP-004",
        seen: true,
        transition: { from: "", to: "suspected" },
      },
    ],
    plan: null, // rs-1.1.0: no plan pre-registered before seeding (ADR-0026)
    planChanged: null,
  };
}

/** A run whose plan was pre-registered before seeding (rs-1.8.0, ADR-0026), and changed since the previous run. */
export function runDetailPreRegistered(v23ok = true): S["RunDetail"] {
  const d = runDetailPass();
  if (!d.manifest) throw new Error("fixture has no manifest");
  return {
    ...d,
    manifest: { ...d.manifest, ruleSet: "rs-1.8.0" },
    plan: {
      version: {
        version: "1.1.0",
        stream: "sim/chat/sim-chat-core/sim-list-all",
        definitionSha256:
          "90e82dfc886f0894aa5b1fd0d2fbce4e7cc4b3a0a3ce6e0ac3c4e0e30b0d5a11",
        subjectSha256:
          "ea974fc224d9487f4009c86a6b2a81ac03837e84b0ce2c31aaa319c27866eb10",
        supersedes:
          "3f7fd70d507043160b4d0f91411d5d2af875642fa285878a0a264f075be649af",
      },
      preRegisteredAt: "2026-12-16T09:19:58Z",
      firstSeedRequestAt: "2026-12-16T09:19:58.775492240Z",
      planPrecedesSeed: v23ok
        ? {
            status: "pass",
            detail:
              "plan 1.1.0 of sim/chat/sim-chat-core/sim-list-all; seed record and ground truth match the pre-registration",
          }
        : {
            status: "fail",
            detail:
              "PLAN AFTER SEED: the pre-registration was time-stamped 2026-12-16T09:20:05Z, after the first seed request at 2026-12-16T09:19:58.775492240Z",
          },
    },
    planChanged: { from: "1.0.0", to: "1.1.0" },
  };
}

/** RUN_PASS: a later PASS run of the same stream with a different rule set, recipe and build. */
export function runDetailPass(): S["RunDetail"] {
  const d = runDetail(true);
  if (!d.manifest) throw new Error("fixture has no manifest");
  return {
    ...d,
    run: {
      ...d.run,
      runId: RUN_PASS,
      seq: 14,
      at: "2026-12-16T09:20:00Z",
      verdict: "PASS",
      driftSignatures: 0,
      driftEvents: 1,
    },
    manifest: {
      ...d.manifest,
      runId: RUN_PASS,
      ruleSet: "rs-1.2.0",
      verdict: "PASS",
      findings: 0,
      findingsByRule: [],
      configurationFingerprint:
        "18182edf75f907161eaed32682605da5e0fb9e7ef7156db5b6187754fb5897e3",
      configurationComponents: componentsB,
    },
    verification: { ...d.verification, recomputedVerdict: "PASS" },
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
      planChanged: null,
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
  summary: {
    streams: 1,
    driftDetected: 1,
    underConfirmation: 0,
    pass: 0,
    inconclusive: 0,
    notTested: 0,
  },
  streams: [
    {
      stream: "sim/chat/sim-chat-core/sim-list-all",
      provider: "sim",
      status: "drift-detected",
      runs: 7,
      verdicts: { FAIL: 3, PASS: 4 },
      lastRun: { runId: RUN_FAIL, at: "2026-12-15T23:02:15Z", verdict: "FAIL" },
      gapSlots: 2,
      gaps: [
        {
          from: "2026-12-17T09:00:00Z",
          to: "2026-12-18T09:00:00Z",
          slots: 2,
          reason: "missed",
        },
      ],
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
        {
          signature: "MEAN-002|general|m-edited||edited",
          rule: "MEAN-002",
          status: "confirmed",
          firstSeen: RUN_FAIL,
        },
      ],
    },
  ],
  providerChanges: [],
  changeWatcher: false,
};

export const RUN_BASE = "run_0a3b5c7d9e1f20304050607080901a2b";
const SIG = "MEAN-002|general|m-edited||edited";
const STREAM = "sim/chat/sim-chat-core/sim-list-all";
const components = (collector: string): Record<string, string> => ({
  api: "a1".repeat(32),
  collector,
  engine: "e1".repeat(32),
  environment: "e2".repeat(32),
  fixture: "f1".repeat(32),
  normalizers: "n1".repeat(32),
  recipe: "r1".repeat(32),
  ruleSet: "r2".repeat(32),
  tenant: "t1".repeat(32),
});
const record = (edited: boolean, postedAt: string): S["CanonicalItem"] => ({
  kind: "chat.message",
  container: "general",
  providerId: "i_f4fb0fde6c08f96a",
  marker: "EM1-ae843708-m-edited",
  fields: {
    author: "carol",
    postedAt,
    text: "Meeting cancelled. [EM1-ae843708-m-edited]",
  },
  deleted: false,
  edited,
  rawRef: "93".repeat(32),
  position: 2,
});
const finding: S["IssueFinding"] = {
  rule: "MEAN-002",
  class: "meaning",
  severity: "critical",
  category: "misinterpretation",
  container: "general",
  key: "m-edited",
  childKey: "",
  field: "edited",
  providerId: "i_f4fb0fde6c08f96a",
  expected: "true",
  observed: "false",
  rawRef: "93".repeat(32),
  requests: [3],
  explanation:
    "Item was edited after creation, but the collection does not show it as edited.",
  annotations: [],
  limitation: "",
};
const verifiedPack = {
  state: "verified",
  detail: "all checks of the offline verifier passed on this request",
} as const;

/** An open (confirmed) issue whose baseline and first failing run both verify; nothing on our side changed. */
export function issueDetail(): S["DriftIssueDetail"] {
  return {
    ledger,
    issue: {
      stream: STREAM,
      signature: SIG,
      rule: "MEAN-002",
      status: "confirmed",
      firstSeen: RUN_FAIL,
      lastSeen: RUN_FAIL,
      confirmedIn: RUN_FAIL,
      consecutive: 2,
      window: [false, true, true],
    },
    rule: {
      id: "MEAN-002",
      name: "Edit state or history lost",
      firesWhen:
        "The edit flag or prior versions the provider is declared to expose are missing or wrong.",
      class: "meaning",
      severity: "critical",
      category: "misinterpretation",
      ruleSet: "rs-1.0.0",
    },
    firstSeenAt: "2026-12-15T22:51:59Z",
    openSince: "2026-12-15T22:51:59Z",
    resolvedAt: null,
    events: [
      {
        seq: 12,
        stream: STREAM,
        signature: SIG,
        rule: "MEAN-002",
        from: "",
        to: "suspected",
        runId: RUN_FAIL,
        at: "2026-12-15T22:51:59Z",
        configChanged: [],
        planChanged: null,
      },
      {
        seq: 13,
        stream: STREAM,
        signature: SIG,
        rule: "MEAN-002",
        from: "suspected",
        to: "confirmed",
        runId: RUN_FAIL,
        at: "2026-12-15T23:51:59Z",
        configChanged: [],
        planChanged: null,
      },
    ],
    baseline: {
      runId: RUN_BASE,
      seq: 11,
      at: "2026-12-15T21:51:59Z",
      verdict: "PASS",
      pack: verifiedPack,
      findings: [],
    },
    firstSeenRun: {
      runId: RUN_FAIL,
      seq: 12,
      at: "2026-12-15T22:51:59Z",
      verdict: "FAIL",
      pack: verifiedPack,
      findings: [finding],
    },
    lastSeenRun: {
      runId: RUN_FAIL,
      seq: 12,
      at: "2026-12-15T22:51:59Z",
      verdict: "FAIL",
      pack: verifiedPack,
      findings: [finding],
    },
    items: [
      {
        key: "m-edited",
        kind: "chat.message",
        container: "general",
        marker: "EM1-ae843708-m-edited",
        before: {
          runId: RUN_BASE,
          record: record(true, "2026-12-15T21:52:00Z"),
          matches: 1,
          request: {
            seq: 0,
            method: "GET",
            endpoint: "/api/containers/c_1/items?limit=10",
            status: 200,
            page: 0,
            startedAt: "2026-12-15T21:52:01Z",
            durationMillis: 1,
            headers: {
              "content-type": "application/json",
              "x-sim-api-version": "sim-2026-01",
            },
          },
        },
        after: {
          runId: RUN_FAIL,
          record: record(false, "2026-12-15T22:52:00Z"),
          matches: 1,
          request: null,
        },
      },
    ],
    itemsOmitted: 0,
    configuration: {
      baseline: {
        runId: RUN_BASE,
        recorded: true,
        sha256: "c5".repeat(32),
        components: components("c0".repeat(32)),
      },
      firstSeen: {
        runId: RUN_FAIL,
        recorded: true,
        sha256: "c5".repeat(32),
        components: components("c0".repeat(32)),
      },
      compared: true,
      changed: [],
    },
    changeLinks: { state: "not-configured", links: [] },
  };
}

export const RUN_FLAKY = "run_5c1d2e3f405162738495a6b7c8d9e0f1";
const CHAT = "sim/chat/sim-chat-core/sim-list-all";
const MAIL = "sim/mail/sim-mail-core/sim-list-all";
const fp = "c".repeat(64);
const plan = (run: string): S["PackPlan"] => ({
  planPayloadSha256: run.slice(4).padEnd(64, "0"),
  fixture: { name: "sim-chat-core", version: "1.0.0" },
  recipe: "sim-list-all",
  ruleSet: "rs-1.0.0",
  engineVersion: "0.1.0",
  collectorVersion: "sim-0.1.0",
});
const packRun = (
  runId: string,
  at: string,
  verdict: S["Verdict"],
  flaky = false,
  seq = 1,
): S["PackRun"] => ({
  runId,
  seq,
  stream: CHAT,
  at,
  verdict,
  manifestSha256: "d".repeat(64),
  flaky,
  pack: { present: true, manifestSha256: "d".repeat(64), matchesLedger: true },
  configurationFingerprint: fp,
  plan: plan(runId),
});

/** GET /api/v1/packs/preview for 2026-12-01 to 2026-12-01 (one UTC day), all streams. */
export function packPreview(): S["PackPreview"] {
  return {
    ledger,
    period: {
      from: "2026-12-01T00:00:00Z",
      to: "2026-12-02T00:00:00Z",
      endInclusive: true,
    },
    selection: { streamsRequested: false, streams: [CHAT, MAIL], leftOut: [] },
    completeness: {
      runsCanBeExcluded: false,
      statement:
        "Every run the ledger records for the selected streams inside the period is in the pack, whatever its result: failing (FAIL), INCONCLUSIVE and flaky runs cannot be excluded (PRD FR-EVD-07).",
      narrowing:
        "The only way to change what is in the pack is to narrow the period or the streams. The narrowing is recorded.",
      runs: 3,
      pass: 1,
      warn: 0,
      fail: 1,
      inconclusive: 0,
      flaky: 1,
      gapSlots: 2,
    },
    runs: [
      packRun(RUN_PASS, "2026-12-01T09:00:02Z", "PASS", false, 0),
      packRun(RUN_FAIL, "2026-12-01T10:00:02Z", "FAIL", false, 1),
      packRun(RUN_FLAKY, "2026-12-01T11:00:02Z", "PASS", true, 2),
    ],
    summary: [
      {
        stream: CHAT,
        runs: 3,
        pass: 2,
        warn: 0,
        fail: 1,
        inconclusive: 0,
        flaky: 1,
        firstRun: "2026-12-01T09:00:02Z",
        lastRun: "2026-12-01T11:00:02Z",
        gapSlots: 2,
      },
      {
        stream: MAIL,
        runs: 0,
        pass: 0,
        warn: 0,
        fail: 0,
        inconclusive: 0,
        flaky: 0,
        firstRun: null,
        lastRun: null,
        gapSlots: 0,
      },
    ],
    gaps: gaps.gaps.slice(0, 1),
    driftEvents: [
      {
        seq: 1,
        stream: CHAT,
        signature: "MEAN-002|general|m-edited||edited",
        rule: "MEAN-002",
        from: "",
        to: "suspected",
        runId: RUN_FAIL,
        at: "2026-12-01T10:00:02Z",
        configChanged: [],
        planChanged: null,
      },
    ],
    openIssuesAtPeriodEnd: [],
    planVersions: [
      {
        fixture: { name: "sim-chat-core", version: "1.0.0" },
        recipe: "sim-list-all",
        ruleSet: "rs-1.0.0",
        engineVersion: "0.1.0",
        collectorVersion: "sim-0.1.0",
        streams: [CHAT],
        runs: [RUN_PASS, RUN_FAIL, RUN_FLAKY],
      },
    ],
    configurations: [
      {
        recorded: true,
        sha256: fp,
        components: { engine: "e".repeat(64) },
        runs: [RUN_PASS, RUN_FAIL, RUN_FLAKY],
      },
    ],
    limitationsRegistry: {
      version: "lr-1.0.0",
      hash: `sha256:${"f".repeat(64)}`,
    },
    blockers: [],
    commands: {
      bundle:
        'emctl bundle --store "$EM_STORE" --out "$EM_PACK_DIR" --from 2026-12-01T00:00:00Z --to 2026-12-02T00:00:00Z',
      verify:
        'emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" "$EM_PACK_DIR"',
      variables: [
        {
          name: "EM_STORE",
          meaning: "The run store on the machine that holds the signing key.",
        },
        {
          name: "EM_PACK_DIR",
          meaning: "A new directory for the period pack.",
        },
      ],
      note: "To build the pack yourself instead, run the commands on a machine that holds the publisher's signing key.",
    },
    wording: "Objective test results for the listed test streams and period.",
  };
}

// Alert delivery history (GET /api/v1/alerts/deliveries), shaped like emserver output.
export const DELIVERY_FAILED = "5146c448dcaa85096b075e855d10dfb6";
export const DELIVERY_PENDING = "8e0b1c2d3e4f5061728394a5b6c7d8e9";
export const DELIVERY_OK = "0a1b2c3d4e5f60718293a4b5c6d7e8f9";

const failedDelivery: S["AlertDelivery"] = {
  deliveryId: DELIVERY_FAILED,
  alertId: "612d2e5a89328bb6354d50098b7e3e6e",
  kind: "drift",
  ledgerSeq: 12,
  destination: "webhook siem.lab.example",
  state: "failed",
  attempts: 3,
  firstAt: "2026-12-16T09:00:00.000Z",
  lastAt: "2026-12-16T09:00:03.500Z",
  lastAttempt: {
    at: "2026-12-16T09:00:03.500Z",
    attempt: 3,
    outcome: "failed",
    httpStatus: 404,
    errorClass: "http-4xx",
    error: "receiver answered 404 unknown hook [redacted]",
  },
};

const pendingDelivery: S["AlertDelivery"] = {
  deliveryId: DELIVERY_PENDING,
  alertId: "612d2e5a89328bb6354d50098b7e3e6e",
  kind: "drift",
  ledgerSeq: 12,
  destination: "slack hooks.slack.com",
  state: "pending",
  attempts: 1,
  firstAt: "2026-12-16T08:59:00.000Z",
  lastAt: "2026-12-16T08:59:00.000Z",
  lastAttempt: {
    at: "2026-12-16T08:59:00.000Z",
    attempt: 1,
    outcome: "deferred",
    httpStatus: 429,
    errorClass: "rate-limited",
    error: "receiver answered 429",
    notBefore: "2026-12-16T09:10:00Z",
  },
};

const okDelivery: S["AlertDelivery"] = {
  deliveryId: DELIVERY_OK,
  alertId: "77aa00bb11cc22dd33ee44ff55667788",
  kind: "test",
  ledgerSeq: -1,
  destination: "email smtp.lab.example:587",
  state: "delivered",
  attempts: 1,
  firstAt: "2026-12-16T08:00:00.000Z",
  lastAt: "2026-12-16T08:00:00.000Z",
  lastAttempt: {
    at: "2026-12-16T08:00:00.000Z",
    attempt: 1,
    outcome: "delivered",
  },
};

export const alertDeliveries: S["AlertDeliveryList"] = {
  recorded: true,
  totals: { delivered: 1, pending: 1, failed: 1 },
  deliveries: [failedDelivery, pendingDelivery, okDelivery],
  truncated: false,
  unreadableLines: 0,
};

export const alertDeliveriesNone: S["AlertDeliveryList"] = {
  recorded: false,
  totals: { delivered: 0, pending: 0, failed: 0 },
  deliveries: [],
  truncated: false,
  unreadableLines: 0,
};

/** One delivery (deliveryId given) with every attempt, oldest first. */
export const alertDeliveryFailed: S["AlertDeliveryList"] = {
  ...alertDeliveries,
  deliveries: [failedDelivery],
  attempts: [
    {
      at: "2026-12-16T09:00:00.000Z",
      attempt: 1,
      outcome: "retrying",
      httpStatus: 503,
      errorClass: "http-5xx",
      error: "receiver answered 503",
      retryInMs: 750,
    },
    {
      at: "2026-12-16T09:00:01.250Z",
      attempt: 2,
      outcome: "retrying",
      errorClass: "timeout",
      error: "no answer within 10s",
      retryInMs: 1500,
    },
    failedDelivery.lastAttempt,
  ],
};

/** GET /api/v1/drift/issues/raw for the issue above's item m-edited (FR-WEB-02). */
export function rawItem(
  side: "before" | "after",
  state: S["RawItem"]["state"] = "located",
): S["RawItem"] {
  const raw =
    side === "before"
      ? '{"id":"sim-msg-0001","text":"hello <b>x</b>","edited":true}'
      : '{"id":"sim-msg-0001","text":"hello <b>x</b>","edited":false}';
  const located = state === "located";
  const run = side === "before" ? RUN_BASE : RUN_FAIL;
  return {
    ledger,
    stream: STREAM,
    signature: SIG,
    side,
    state,
    detail: located ? "" : "the item's ID is not in the captured page",
    run: {
      runId: run,
      seq: side === "before" ? 11 : 12,
      at: "2026-12-15T21:51:59Z",
      verdict: side === "before" ? "PASS" : "FAIL",
      pack: verifiedPack,
    },
    key: "m-edited",
    providerId: "sim-msg-0001",
    matches: 1,
    request: {
      seq: 1,
      method: "GET",
      pathTemplate: "/api/containers/{containerId}/items",
      origin: "http://sim.invalid",
      status: 200,
      page: 1,
      pageTokenParam: side === "after" ? "cursor" : null,
      pageTokenSha256: side === "after" ? "ab".repeat(32) : null,
      startedAt: "2026-12-15T21:52:01Z",
      durationMillis: 1,
      retry: false,
    },
    capture: { sha256: "ca".repeat(32), bytes: 512 },
    location: located
      ? { pointer: "/items/0", matchedBy: "id", matches: 1 }
      : null,
    raw: located ? raw : null,
    rawBytes: located ? raw.length : 0,
    rawSha256: located ? "fe".repeat(32) : "",
    limits: { pageBytes: 16 << 20, itemBytes: 1 << 20 },
  };
}

/** GET /api/v1/keys/history: a root key that added a second key and was then retired (F-EVD-10). */
export function keyHistory(
  state: S["KeyHistory"]["state"] = "verified",
): S["KeyHistory"] {
  const root = "1a".repeat(32);
  const second = "2b".repeat(32);
  const shown = state === "verified" || state === "integrity-only";
  return {
    state,
    detail:
      state === "verified"
        ? "the chain, every signature and every RFC 3161 time-stamp check against the root key and TSA root read from the store's keys/ directory"
        : state === "not-configured"
          ? "no key history is configured"
          : state === "unverified"
            ? "key history line 2: signature does not verify"
            : "the hash chain and signatures verify; no independently obtained root key to anchor it",
    source: state === "not-configured" ? "none" : "store",
    trust: { publisherKey: "store", tsaRoot: "store" },
    sha256: state === "not-configured" ? "" : "5e".repeat(32),
    bytes: state === "not-configured" ? 0 : 4096,
    root: shown ? root : "",
    head: shown ? "9d".repeat(32) : "",
    events: shown ? 3 : 0,
    keys: shown
      ? [
          {
            keyId: root,
            publicKey: "AAAA",
            root: true,
            status: "retired",
            addedAt: "2026-12-01T00:00:00Z",
            addedBy: root,
            retiredAt: "2026-12-10T00:00:00Z",
            compromisedSince: null,
          },
          {
            keyId: second,
            publicKey: "BBBB",
            root: false,
            status: "active",
            addedAt: "2026-12-05T00:00:00Z",
            addedBy: root,
            retiredAt: null,
            compromisedSince: null,
          },
        ]
      : [],
    log: shown
      ? [
          {
            seq: 0,
            type: "add",
            keyId: root,
            signer: root,
            at: "2026-12-01T00:00:00Z",
            reason: "",
            compromisedSince: null,
            payloadSha256: "01".repeat(32),
            counted: true,
          },
          {
            seq: 1,
            type: "add",
            keyId: second,
            signer: root,
            at: "2026-12-05T00:00:00Z",
            reason: "rotation",
            compromisedSince: null,
            payloadSha256: "02".repeat(32),
            counted: true,
          },
          {
            seq: 2,
            type: "retire",
            keyId: root,
            signer: second,
            at: "2026-12-10T00:00:00Z",
            reason: "rotation done",
            compromisedSince: null,
            payloadSha256: "9d".repeat(32),
            counted: true,
          },
        ]
      : [],
  };
}
