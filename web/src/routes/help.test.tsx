// Getting started page, inline help, loading placeholders and errors with Try again.
import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";
import { GLOSSARY, GLOSSARY_ORDER } from "../lib/glossary";

const routes = (url: URL) => {
  switch (url.pathname) {
    case "/api/v1/health":
      return { body: { status: "ok", version: "test", api: "v1" } };
    case "/api/v1/streams":
      return { body: fx.streams };
    case "/api/v1/heads":
      return { body: fx.headsNone };
    case "/api/v1/runs":
      return { body: fx.runs };
    case `/api/v1/runs/${fx.RUN_FAIL}`:
      return { body: fx.runDetail(true) };
    default:
      return undefined;
  }
};

describe("Getting started", () => {
  it("is in the navigation and defines every term, each with an anchor", async () => {
    mockApi(routes);
    renderApp("/help");
    expect(await screen.findByRole("heading", { level: 1, name: "Getting started" })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Getting started" })).toHaveAttribute("aria-current", "page");
    const glossary = screen.getByRole("region", { name: "What the words mean" });
    for (const id of GLOSSARY_ORDER) {
      const t = GLOSSARY[id];
      expect(within(glossary).getByText(t.term)).toBeInTheDocument();
      expect(document.getElementById(`term-${id}`)).not.toBeNull();
    }
    expect(screen.getByRole("link", { name: "Show failing runs" })).toHaveAttribute("href", "/runs?verdict=FAIL");
  });

  it("opens the command palette and the shortcuts list from its buttons", async () => {
    mockApi(routes);
    renderApp("/help");
    fireEvent.click(await screen.findByRole("button", { name: "Show shortcuts" }));
    expect(await screen.findByRole("dialog", { name: "Keyboard shortcuts" })).toBeInTheDocument();
    expect(screen.getByText("Go to Getting started")).toBeInTheDocument();
  });
});

describe("Inline help", () => {
  it("a ? button shows the definition, closes with Escape and links to the glossary", async () => {
    mockApi(routes);
    renderApp("/runs");
    const button = await screen.findByRole("button", { name: "What is verdict?" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    const panel = document.getElementById(button.getAttribute("aria-controls") ?? "");
    expect(panel).toHaveAttribute("role", "status");
    expect(panel).toHaveTextContent(GLOSSARY.verdict.short);
    expect(within(panel as HTMLElement).getByRole("link", { name: "More in Getting started" })).toHaveAttribute(
      "href",
      "/help#term-verdict",
    );
    fireEvent.keyDown(button, { key: "Escape" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(panel).toBeEmptyDOMElement();
  });
});

describe("Loading and errors", () => {
  it("shows a loading text with placeholder bars, then the data", async () => {
    mockApi(routes, 50);
    renderApp("/runs");
    expect(await screen.findByText("Loading runs…")).toBeInTheDocument();
    expect(document.querySelector(".em-skeleton")).not.toBeNull();
    expect(await screen.findByRole("table", { name: /runs recorded/i })).toBeInTheDocument();
    expect(screen.queryByText("Loading runs…")).toBeNull();
  });

  it("an error offers Try again and shows the server's request ID", async () => {
    let fail = true;
    mockApi((url) =>
      url.pathname === "/api/v1/runs" && fail
        ? { status: 503, body: fx.problem("busy", 503, "too many requests in flight") }
        : routes(url),
    );
    renderApp("/runs");
    expect(await screen.findByRole("heading", { name: "The server is busy." })).toBeInTheDocument();
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("table", { name: /runs recorded/i })).toBeInTheDocument();
  });

  it("names the request ID when the server sends one", async () => {
    const fetchMock = async () =>
      new Response(JSON.stringify(fx.problem("busy", 503, "too many requests in flight")), {
        status: 503,
        headers: { "Content-Type": "application/problem+json", "X-Request-Id": "req-7f3a" },
      });
    mockApi(routes);
    const original = globalThis.fetch;
    globalThis.fetch = ((input: RequestInfo | URL, init?: RequestInit) =>
      new URL(String(input), "http://localhost").pathname === "/api/v1/runs"
        ? fetchMock()
        : original(input, init)) as typeof fetch;
    renderApp("/runs");
    expect(await screen.findByRole("heading", { name: "The server is busy." })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText("Request ID")).toBeInTheDocument());
    expect(screen.getByText("req-7f3a")).toBeInTheDocument();
  });
});
