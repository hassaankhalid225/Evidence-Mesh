// "Generate pack" on the pack preview page (ADR-0024, F-WEB-04 / FR-WEB-04): who sees it, what the
// create request carries (If-Match with the preview's ETag, an Idempotency-Key), the progress, the
// download and the emverify command, cancelling, failures and refusals.
import { describe, expect, it } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import type { PackJob } from "../api/client";
import { mockApi, renderApp, type Route } from "../test/render";
import * as fx from "../test/fixtures";

const JOB = "job_0123456789abcdef01234567";
const BUNDLE = "bundle_0123456789abcdef0123456789abcdef";
const ETAG = `"${"ab".repeat(32)}"`;
const SHA = "cd".repeat(32);
const KEY = "ef".repeat(32);
const CHAT = "sim/chat/sim-chat-core/sim-list-all";
const MAIL = "sim/mail/sim-mail-core/sim-list-all";

const CSRF = "c".repeat(43);

const reviewer = {
  method: "session",
  subject: "qr",
  email: "qr@example.com",
  expiresAt: "2026-12-16T10:00:00Z",
  role: "Quality Reviewer",
  permissions: ["read", "pack:generate", "alerts:admin"],
  csrfToken: CSRF,
};
const viewer = { ...reviewer, subject: "v", role: "Viewer", permissions: ["read"] };

function job(state: PackJob["state"], extra: Partial<PackJob> = {}): PackJob {
  const steps = ["checking", "building", "archiving", "verifying", "done"];
  const done = state === "succeeded";
  return {
    jobId: JOB,
    kind: "period-pack",
    state,
    step: done ? "done" : state === "queued" ? "queued" : "building",
    stepsDone: done ? 5 : state === "queued" ? 0 : 1,
    stepsTotal: 5,
    steps,
    createdAt: "2026-12-15T09:00:00Z",
    startedAt: state === "queued" ? null : "2026-12-15T09:00:01Z",
    finishedAt: done || state === "failed" || state === "cancelled" ? "2026-12-15T09:00:09Z" : null,
    expiresAt: done || state === "failed" || state === "cancelled" ? "2026-12-22T09:00:09Z" : null,
    createdBy: { authMethod: "session", subject: "qr" },
    request: { kind: "period-pack", from: "2026-12-01T00:00:00Z", to: "2026-12-02T00:00:00Z" },
    result: done
      ? {
          filename: `${BUNDLE}.zip`,
          bytes: 2_500_000,
          sha256: SHA,
          download: `/api/v1/packs/jobs/${JOB}/download`,
          bundleId: BUNDLE,
          runId: null,
          runs: 3,
          signingKeyId: KEY,
          verify: {
            command: `emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" ${BUNDLE}.zip`,
            variables: [
              { name: "EM_PUBLISHER_KEY", meaning: "the publisher's root public key, obtained independently" },
              { name: "EM_TSA_ROOT", meaning: "the time-stamping root, obtained independently" },
            ],
            note: "Run it on the downloaded ZIP; obtain the key and the TSA root independently.",
          },
        }
      : null,
    error: null,
    wording:
      "The result is objective test evidence for the recipient's own method validation or verification. Check it offline with emverify before relying on it.",
    links: { self: `/api/v1/packs/jobs/${JOB}`, download: `/api/v1/packs/jobs/${JOB}/download` },
    ...extra,
  };
}

interface Server {
  me?: object;
  preview?: ReturnType<typeof fx.packPreview>;
  create?: { status: number; body: unknown };
  /** The job states GET answers, one per poll; the last one repeats. */
  states?: PackJob[];
}

function serve(s: Server) {
  const states = [...(s.states ?? [job("succeeded")])];
  let cancelled = false;
  return mockApi((url, init): ReturnType<Route> => {
    const method = init?.method ?? "GET";
    switch (url.pathname) {
      case "/api/v1/health":
        return { body: { status: "ok", version: "test", api: "v1" } };
      case "/api/v1/me":
        return s.me ? { body: s.me } : undefined;
      case "/api/v1/streams":
        return { body: fx.streams };
      case "/api/v1/packs/preview":
        return { body: s.preview ?? fx.packPreview(), headers: { ETag: ETAG } };
      case "/api/v1/packs/jobs":
        if (method !== "POST") return undefined;
        return s.create ?? { status: 202, body: job("queued"), headers: { Location: `/api/v1/packs/jobs/${JOB}` } };
      case `/api/v1/packs/jobs/${JOB}`:
        if (method === "DELETE") {
          cancelled = true;
          return { body: job("cancelled") };
        }
        if (cancelled) return { body: job("cancelled") };
        return { body: states.length > 1 ? states.shift() : states[0] };
      default:
        return undefined;
    }
  });
}

const calls = (fetchMock: ReturnType<typeof mockApi>, path: string, method = "GET") =>
  fetchMock.mock.calls.filter(
    (c) => new URL(String(c[0]), "http://localhost").pathname === path && (c[1]?.method ?? "GET") === method,
  );

async function generate() {
  const button = await screen.findByRole("button", { name: "Generate pack" });
  await act(async () => {
    fireEvent.click(button);
  });
}

describe("Generate pack", () => {
  it("is not offered without pack:generate, and the build command still is", async () => {
    const fetchMock = serve({ me: viewer });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    expect(await screen.findByText(/needs the permission/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate pack" })).toBeNull();
    expect(screen.getByText(fx.packPreview().commands.bundle)).toBeInTheDocument();
    expect(calls(fetchMock, "/api/v1/packs/jobs", "POST")).toEqual([]);
  });

  it("creates a job with If-Match and an Idempotency-Key, shows its progress, then the download and the emverify command", async () => {
    const fetchMock = serve({ me: reviewer, states: [job("running"), job("succeeded")] });
    const { container } = renderApp("/packs?from=2026-12-01&to=2026-12-01");
    await generate();
    const post = calls(fetchMock, "/api/v1/packs/jobs", "POST");
    expect(post).toHaveLength(1);
    const init = post[0]?.[1] ?? {};
    expect(JSON.parse(String(init.body))).toEqual({
      kind: "period-pack",
      from: "2026-12-01T00:00:00Z",
      to: "2026-12-02T00:00:00Z",
    });
    const headers = init.headers as Record<string, string>;
    expect(headers["If-Match"]).toBe(ETAG);
    expect(headers["Idempotency-Key"]).toMatch(/^"[0-9a-f-]{16,64}"$/);
    expect(headers["Content-Type"]).toBe("application/json");
    // The write API's CSRF rule (ADR-0023 §1): the session's token from /api/v1/me.
    expect(headers["X-CSRF-Token"]).toBe(CSRF);
    expect(init.credentials).toBe("same-origin");
    // Progress first (the job is running), then the result.
    expect(await screen.findByText(/Step 2 of 5: Building and signing the pack/)).toBeInTheDocument();
    expect(screen.getByRole("progressbar", { name: "Pack generation progress" })).toBeInTheDocument();
    const link = await screen.findByRole("link", { name: `Download ${BUNDLE}.zip` }, { timeout: 5000 });
    expect(link).toHaveAttribute("href", `/api/v1/packs/jobs/${JOB}/download`);
    expect(link).toHaveAttribute("download", `${BUNDLE}.zip`);
    expect(screen.getByText(/passed the server's own verification/)).toBeInTheDocument();
    expect(screen.getByText(`emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" ${BUNDLE}.zip`)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /copy check it offline \(emverify\)/i })).toBeInTheDocument();
    expect(screen.getByText(/objective test evidence/)).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).toBeNull();
    // Polling stops once the job is final.
    const polls = calls(fetchMock, `/api/v1/packs/jobs/${JOB}`).length;
    await new Promise((r) => setTimeout(r, 1300));
    expect(calls(fetchMock, `/api/v1/packs/jobs/${JOB}`)).toHaveLength(polls);
    const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
    expect(result.violations.map((v) => v.id)).toEqual([]);
    // "Generate another" starts over with a new idempotency key.
    fireEvent.click(screen.getByRole("button", { name: "Generate another" }));
    await generate();
    const again = calls(fetchMock, "/api/v1/packs/jobs", "POST");
    expect(again).toHaveLength(2);
    expect((again[1]?.[1]?.headers as Record<string, string>)["Idempotency-Key"]).not.toBe(headers["Idempotency-Key"]);
  }, 15000);

  it("sends the chosen streams as the preview states them", async () => {
    const p = fx.packPreview();
    p.selection = { streamsRequested: true, streams: [CHAT], leftOut: [MAIL] };
    const fetchMock = serve({ me: reviewer, preview: p });
    renderApp(`/packs?from=2026-12-01&to=2026-12-01&streams=${encodeURIComponent(CHAT)}`);
    await generate();
    const body = JSON.parse(String(calls(fetchMock, "/api/v1/packs/jobs", "POST")[0]?.[1]?.body)) as { streams: string[] };
    expect(body.streams).toEqual([CHAT]);
  });

  it("cancels a running job", async () => {
    const fetchMock = serve({ me: reviewer, states: [job("running")] });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    await generate();
    const cancel = await screen.findByRole("button", { name: "Cancel" });
    await act(async () => {
      fireEvent.click(cancel);
    });
    const del = calls(fetchMock, `/api/v1/packs/jobs/${JOB}`, "DELETE");
    expect(del).toHaveLength(1);
    expect((del[0]?.[1]?.headers as Record<string, string>)["X-CSRF-Token"]).toBe(CSRF);
    expect(await screen.findByText(/job was cancelled; nothing was offered/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^Download/ })).toBeNull();
  });

  it("shows why a job failed", async () => {
    serve({
      me: reviewer,
      states: [
        job("failed", {
          step: "archiving",
          stepsDone: 2,
          error: { type: "https://evidencemesh.io/problems/pack-too-large", detail: "the pack is over the server's size limit" },
        }),
      ],
    });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    await generate();
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("pack-too-large")).toBeInTheDocument();
    expect(within(alert).getByText(/over the server's size limit/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^Download/ })).toBeNull();
  });

  it("explains a server without a pack signing key", async () => {
    serve({
      me: reviewer,
      create: {
        status: 503,
        body: fx.problem("signing-unavailable", 503, "this server has no pack signing key (emserver --pack-key FILE or --kms-key KEY)"),
      },
    });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    await generate();
    expect(await screen.findByText("This server cannot sign a pack now.")).toBeInTheDocument();
    expect(screen.getByText(/emserver --pack-key FILE/)).toBeInTheDocument();
    expect(screen.getByText("POST /api/v1/packs/jobs")).toBeInTheDocument();
    // The button stays, to try again.
    expect(screen.getByRole("button", { name: "Generate pack" })).toBeEnabled();
  });

  it("says when the preview changed since it was loaded (412)", async () => {
    serve({ me: reviewer, create: { status: 412, body: fx.problem("precondition-failed", 412, "the preview has changed") } });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    await generate();
    expect(await screen.findByText("The preview has changed since you looked at it.")).toBeInTheDocument();
  });

  it("cannot be started while the preview shows a blocker", async () => {
    const p = fx.packPreview();
    p.blockers = ["emctl bundle refuses this selection: there are no runs in the selected period and streams."];
    const fetchMock = serve({ me: reviewer, preview: p });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    const button = await screen.findByRole("button", { name: "Generate pack" });
    expect(button).toBeDisabled();
    fireEvent.click(button);
    await waitFor(() => expect(calls(fetchMock, "/api/v1/packs/jobs", "POST")).toEqual([]));
  });
});
