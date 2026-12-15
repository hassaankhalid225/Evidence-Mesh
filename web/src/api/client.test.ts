import { describe, expect, it, vi } from "vitest";
import { ApiError, apiUrl, getJSON, problemName } from "./client";

const respond = (status: number, body: string, contentType: string) =>
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(body, { status, headers: { "Content-Type": contentType } })),
  );

describe("apiUrl", () => {
  it("builds relative same-origin URLs and drops empty parameters", () => {
    expect(apiUrl("/runs", { stream: "a/b c", verdict: undefined, cursor: "", limit: 50 })).toBe(
      "/api/v1/runs?stream=a%2Fb+c&limit=50",
    );
    expect(apiUrl("/streams")).toBe("/api/v1/streams");
  });
});

describe("getJSON", () => {
  it("returns the JSON body of a 200", async () => {
    respond(200, '{"status":"ok"}', "application/json");
    await expect(getJSON("/api/v1/health")).resolves.toEqual({ status: "ok" });
  });

  it("turns a problem document into an ApiError with the problem", async () => {
    respond(
      503,
      JSON.stringify({
        type: "https://evidencemesh.io/problems/ledger-unverified",
        title: "Service Unavailable",
        status: 503,
        detail: "ledger line 2: entry content does not match its hash",
      }),
      "application/problem+json",
    );
    const err = await getJSON("/api/v1/streams").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    const e = err as ApiError;
    expect(e.status).toBe(503);
    expect(e.problemName).toBe("ledger-unverified");
    expect(e.problem?.detail).toContain("does not match its hash");
  });

  it("keeps the status when the error body is not a problem document", async () => {
    respond(502, "<html>bad gateway</html>", "text/html");
    const e = (await getJSON("/api/v1/streams").catch((x: unknown) => x)) as ApiError;
    expect(e.status).toBe(502);
    expect(e.problem).toBeNull();
  });

  it("refuses a 200 that is not JSON (for example the SPA's index.html)", async () => {
    respond(200, "<!doctype html>", "text/html");
    const e = (await getJSON("/api/v1/streams").catch((x: unknown) => x)) as ApiError;
    expect(e).toBeInstanceOf(ApiError);
    expect(e.message).toContain("Unexpected response type");
  });

  it("reports a network failure as status 0", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => {
        throw new TypeError("Failed to fetch");
      }),
    );
    const e = (await getJSON("/api/v1/streams").catch((x: unknown) => x)) as ApiError;
    expect(e.status).toBe(0);
  });
});

describe("problemName", () => {
  it("only names problems under the EvidenceMesh prefix", () => {
    expect(problemName({ type: "about:blank", title: "", status: 500, detail: "" })).toBe("");
    expect(problemName(null)).toBe("");
  });
});
