import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";
import { matches } from "./CommandPalette";
import { crumbsFor } from "./Breadcrumbs";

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
    case "/api/v1/drift/issues":
      return { body: fx.issues };
    case "/api/v1/drift/events":
      return { body: fx.events };
    default:
      return undefined;
  }
};

describe("App shell", () => {
  it("groups the main navigation and marks the current page, also on a page below it", async () => {
    mockApi(routes);
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("list", { name: "Monitoring" })).toBeInTheDocument();
    expect(within(nav).getByRole("list", { name: "Reports and evidence" })).toBeInTheDocument();
    expect(within(nav).getByRole("link", { name: "Runs" })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: "Overview" })).not.toHaveAttribute("aria-current");
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByRole("link", { name: "Runs" })).toHaveAttribute("href", "/runs");
    expect(within(crumbs).getByText(fx.RUN_FAIL)).toHaveAttribute("aria-current", "page");
  });

  it("collapses the sidebar and remembers it", async () => {
    mockApi(routes);
    renderApp("/");
    const button = await screen.findByRole("button", { name: "Collapse sidebar" });
    expect(button).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(button);
    expect(screen.getByRole("button", { name: "Expand sidebar" })).toHaveAttribute("aria-expanded", "false");
    expect(JSON.parse(window.localStorage.getItem("em-prefs") ?? "{}")).toMatchObject({ sidebarCollapsed: true });
    // The labels stay the accessible names of the links.
    expect(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Drift" })).toBeVisible();
  });

  it("on a small screen: opens the navigation drawer, makes the page inert, closes it with Escape", async () => {
    // A phone-sized window: the (min-width: 1024px) query does not match.
    vi.spyOn(window, "matchMedia").mockImplementation(
      (query: string) =>
        ({
          matches: false,
          media: query,
          onchange: null,
          addEventListener: () => {},
          removeEventListener: () => {},
          addListener: () => {},
          removeListener: () => {},
          dispatchEvent: () => false,
        }) as MediaQueryList,
    );
    mockApi(routes);
    renderApp("/");
    const open = await screen.findByRole("button", { name: "Open navigation" });
    expect(open).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(open);
    expect(open).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("main").closest("[inert]")).not.toBeNull();
    expect(document.activeElement?.closest("#app-sidebar")).not.toBeNull();
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(open).toHaveAttribute("aria-expanded", "false"));
    expect(screen.getByRole("main").closest("[inert]")).toBeNull();
    expect(open).toHaveFocus();
  });

  it("Ctrl+K opens the command palette: pages, streams, runs; Enter opens the active result", async () => {
    mockApi(routes);
    const { history } = renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const input = await screen.findByRole("combobox", { name: /search pages, streams, runs/i });
    const list = screen.getByRole("listbox", { name: "Results" });
    expect(within(list).getByRole("option", { name: /Drift issues and their status changes/ })).toBeInTheDocument();
    // Runs come from the API once the palette is open.
    fireEvent.change(input, { target: { value: fx.RUN_FAIL.slice(0, 12) } });
    const option = await within(list).findByRole("option", { name: new RegExp(fx.RUN_FAIL) });
    expect(option).toHaveAttribute("aria-selected", "true");
    expect(input).toHaveAttribute("aria-activedescendant", option.id);
    fireEvent.keyDown(input, { key: "Enter" });
    await waitFor(() => expect(history.location.pathname).toBe(`/runs/${fx.RUN_FAIL}`));
    expect(screen.queryByRole("combobox", { name: /search pages/i })).toBeNull();
  });

  it("the palette opens a pasted run ID and moves with the arrow keys", async () => {
    mockApi(routes);
    const { history } = renderApp("/");
    fireEvent.click(await screen.findByRole("button", { name: /search or jump to/i }));
    const input = await screen.findByRole("combobox", { name: /search pages/i });
    const id = "run_0123456789abcdef0123456789abcdef";
    fireEvent.change(input, { target: { value: id } });
    expect(screen.getByRole("option", { name: `Open run ${id}` })).toHaveAttribute("aria-selected", "true");
    fireEvent.change(input, { target: { value: "slots" } });
    const list = screen.getByRole("listbox", { name: "Results" });
    const options = within(list).getAllByRole("option");
    expect(options[0]).toHaveAccessibleName(/Gaps/);
    expect(options[0]).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(options[0]).toHaveAttribute("aria-selected", options.length > 1 ? "false" : "true");
    fireEvent.keyDown(input, { key: "ArrowUp" });
    expect(options[0]).toHaveAttribute("aria-selected", "true");
    fireEvent.keyDown(input, { key: "Enter" });
    await waitFor(() => expect(history.location.pathname).toBe("/gaps"));
  });

  it("? shows the keyboard shortcuts; g then r goes to Runs; shortcuts are ignored while typing", async () => {
    mockApi(routes);
    const { history } = renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    fireEvent.keyDown(document.body, { key: "?" });
    const dialog = await screen.findByRole("dialog", { name: "Keyboard shortcuts" });
    expect(within(dialog).getByText("Go to Runs")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Keyboard shortcuts" })).toBeNull());
    fireEvent.keyDown(document.body, { key: "g" });
    fireEvent.keyDown(document.body, { key: "r" });
    await waitFor(() => expect(history.location.pathname).toBe("/runs"));
    await screen.findByRole("heading", { level: 1, name: "Runs" });
    const theme = screen.getByLabelText("Theme");
    fireEvent.keyDown(theme, { key: "g" });
    fireEvent.keyDown(theme, { key: "o" });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 20));
    });
    expect(history.location.pathname).toBe("/runs");
  });

  it("names the page in the breadcrumbs", () => {
    expect(crumbsFor("/")).toEqual([{ label: "Overview" }]);
    expect(crumbsFor("/drift/issue")).toEqual([{ label: "Drift", to: "/drift" }, { label: "Drift issue" }]);
    expect(crumbsFor("/runs/compare")).toEqual([{ label: "Compare runs" }]);
    expect(crumbsFor("/nope")).toEqual([{ label: "Page not found" }]);
  });

  it("palette matching needs every word, in any order and case", () => {
    const item = { group: "Runs", label: "run_abc", detail: "FAIL · sim/mail/x/y", keywords: "" };
    expect(matches(item, "mail fail")).toBe(true);
    expect(matches(item, "MAIL   run_ab")).toBe(true);
    expect(matches(item, "mail pass")).toBe(false);
  });
});
