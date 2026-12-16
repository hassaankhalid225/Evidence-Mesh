import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import { nav } from "../lib/auth";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const routes =
  (list = fx.alertDeliveries) =>
  (url: URL) => {
    switch (url.pathname) {
      case "/api/v1/health":
        return { body: { status: "ok", version: "test", api: "v1" } };
      case "/api/v1/alerts/deliveries": {
        const id = url.searchParams.get("deliveryId");
        if (id === fx.DELIVERY_FAILED) return { body: fx.alertDeliveryFailed };
        if (id) return { status: 404, body: fx.problem("not-found", 404, `no delivery ${id} in the delivery history`) };
        const state = url.searchParams.get("state");
        return {
          body: state ? { ...list, deliveries: list.deliveries.filter((d) => d.state === state) } : list,
        };
      }
      default:
        return undefined;
    }
  };

const forbidden = {
  status: 403,
  body: fx.problem("forbidden", 403, 'the API token "ci" does not have the scope "alerts:admin"'),
};

const deliveryCalls = (fetchMock: ReturnType<typeof mockApi>) =>
  fetchMock.mock.calls
    .map((c) => new URL(String(c[0]), "http://localhost"))
    .filter((u) => u.pathname === "/api/v1/alerts/deliveries");

function defined<T>(v: T | undefined, what: string): T {
  if (v === undefined) throw new Error(`missing ${what}`);
  return v;
}

async function expectNoAxeViolations(container: HTMLElement) {
  // jsdom cannot compute colours; contrast is checked in the browser (see README.md).
  const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

describe("Alert deliveries", () => {
  it("is in the main navigation and lists deliveries with totals, state and destination host", async () => {
    const fetchMock = mockApi(routes());
    const { container } = renderApp("/alerts");
    expect(await screen.findByRole("heading", { level: 1, name: "Alert deliveries" })).toBeInTheDocument();
    const mainNav = screen.getByRole("navigation", { name: "Main" });
    expect(within(mainNav).getByRole("link", { name: "Alert deliveries" })).toHaveAttribute("href", "/alerts");

    const table = await screen.findByRole("table", { name: /alert deliveries, newest last attempt first/i });
    const tiles = screen.getByText("Failed for good").closest("div");
    expect(within(defined(tiles ?? undefined, "tile")).getByText("1")).toBeInTheDocument();
    expect(screen.getByText("Deliveries", { selector: "dt" }).nextElementSibling).toHaveTextContent("3");

    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);
    const row = (id: string) =>
      defined(
        rows.find((r) => within(r).queryByRole("link", { name: id })),
        id,
      );
    const failed = row(fx.DELIVERY_FAILED);
    // State badges carry an icon as well as text (never colour alone).
    const stateCell = defined(within(failed).getAllByRole("cell")[0], "state cell");
    expect(within(stateCell).getByText("failed", { selector: "span" }).querySelector("svg")).not.toBeNull();
    expect(within(failed).getByText("siem.lab.example")).toBeInTheDocument();
    expect(within(failed).getByText("webhook")).toBeInTheDocument();
    expect(
      within(failed).getByText(/HTTP 404 · http-4xx · receiver answered 404 unknown hook \[redacted\]/),
    ).toBeInTheDocument();
    expect(within(failed).getByText("ledger entry 12")).toBeInTheDocument();
    expect(within(row(fx.DELIVERY_PENDING)).getByText("pending", { selector: "span" })).toBeInTheDocument();
    const ok = row(fx.DELIVERY_OK);
    expect(within(ok).getAllByText("delivered", { selector: "span", exact: true })).toHaveLength(2);
    expect(within(ok).getByText("delivery test")).toBeInTheDocument();
    // First and last attempt, shown in UTC.
    expect(within(ok).getAllByText("2026-12-16 08:00:00 UTC", { selector: "time" })).toHaveLength(2);
    expect(screen.getByText("Showing all 3 deliveries.")).toBeInTheDocument();

    const call = defined(deliveryCalls(fetchMock)[0], "deliveries request");
    expect([...call.searchParams.keys()]).toEqual([]);
    await expectNoAxeViolations(container);
  });

  it("filters by state through the URL and says when nothing is in that state", async () => {
    const fetchMock = mockApi(routes());
    const { history } = renderApp("/alerts");
    await screen.findByRole("table", { name: /alert deliveries/i });
    fireEvent.change(screen.getByLabelText("Delivery state"), { target: { value: "failed" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply filter" }));
    await waitFor(() => expect(history.location.search).toBe("?state=failed"));
    await waitFor(() => {
      const rows = within(screen.getByRole("table", { name: /alert deliveries/i }))
        .getAllByRole("row")
        .slice(1);
      expect(rows).toHaveLength(1);
    });
    expect(screen.getByRole("heading", { name: "Deliveries: Failed" })).toBeInTheDocument();
    expect(deliveryCalls(fetchMock).some((u) => u.searchParams.get("state") === "failed")).toBe(true);
    // Totals cover the whole history, whatever the filter.
    expect(screen.getByText("Deliveries", { selector: "dt" }).nextElementSibling).toHaveTextContent("3");
    expect(screen.getByRole("link", { name: "Clear filter" })).toHaveAttribute("href", "/alerts");

    const none = {
      ...fx.alertDeliveries,
      deliveries: fx.alertDeliveries.deliveries.filter((d) => d.state !== "pending"),
    };
    mockApi(routes(none));
    fireEvent.change(screen.getByLabelText("Delivery state"), { target: { value: "pending" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply filter" }));
    expect(await screen.findByText(/no deliveries are in the state .pending./i)).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it("ignores an unknown state in the URL", async () => {
    const fetchMock = mockApi(routes());
    renderApp("/alerts?state=bogus");
    await screen.findByRole("table", { name: /alert deliveries/i });
    expect(deliveryCalls(fetchMock).every((u) => !u.searchParams.has("state"))).toBe(true);
  });

  it("shows one delivery with every attempt", async () => {
    const fetchMock = mockApi(routes());
    const { container, history } = renderApp("/alerts");
    const table = await screen.findByRole("table", { name: /alert deliveries/i });
    fireEvent.click(within(table).getByRole("link", { name: fx.DELIVERY_FAILED }));
    await waitFor(() => expect(history.location.pathname).toBe(`/alerts/${fx.DELIVERY_FAILED}`));
    const attempts = await screen.findByRole("table", { name: /every attempt of this delivery/i });
    expect(deliveryCalls(fetchMock).some((u) => u.searchParams.get("deliveryId") === fx.DELIVERY_FAILED)).toBe(true);

    const rows = within(attempts).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);
    const [first, second, third] = [defined(rows[0], "row 1"), defined(rows[1], "row 2"), defined(rows[2], "row 3")];
    expect(within(first).getByText("2026-12-16 09:00:00 UTC")).toBeInTheDocument();
    expect(within(first).getByText("siem.lab.example")).toBeInTheDocument();
    expect(within(first).getByText("retrying", { selector: "span" })).toBeInTheDocument();
    expect(within(first).getByText("503")).toBeInTheDocument();
    expect(within(first).getByText("http-5xx")).toBeInTheDocument();
    expect(within(first).getByText("receiver answered 503")).toBeInTheDocument();
    expect(within(first).getByText("750 ms")).toBeInTheDocument();
    expect(within(second).getByText("timeout")).toBeInTheDocument();
    expect(within(second).getByText("1.5 s")).toBeInTheDocument();
    // No HTTP status when the receiver did not answer.
    expect(within(second).getAllByText("none").length).toBeGreaterThan(0);
    expect(within(third).getByText("failed", { selector: "span" })).toBeInTheDocument();
    expect(within(third).getByText("404")).toBeInTheDocument();
    expect(within(third).getByText("receiver answered 404 unknown hook [redacted]")).toBeInTheDocument();

    expect(screen.getByText(`emctl alerts redeliver --delivery ${fx.DELIVERY_FAILED}`)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All alert deliveries" })).toHaveAttribute("href", "/alerts");
    // The navigation entry stays marked on the detail page.
    expect(
      within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Alert deliveries" }),
    ).toHaveAttribute("aria-current", "page");
    await expectNoAxeViolations(container);
  });

  it("shows a deferred attempt's not-before time", async () => {
    const pending = defined(fx.alertDeliveries.deliveries[1], "pending delivery");
    mockApi((url) =>
      url.pathname === "/api/v1/alerts/deliveries" && url.searchParams.get("deliveryId") === fx.DELIVERY_PENDING
        ? { body: { ...fx.alertDeliveries, deliveries: [pending], attempts: [pending.lastAttempt] } }
        : routes()(url),
    );
    renderApp(`/alerts/${fx.DELIVERY_PENDING}`);
    const attempts = await screen.findByRole("table", { name: /every attempt of this delivery/i });
    expect(within(attempts).getByText("not before")).toBeInTheDocument();
    expect(within(attempts).getByText("2026-12-16 09:10:00 UTC")).toBeInTheDocument();
    expect(within(attempts).getByText("deferred", { selector: "span" })).toBeInTheDocument();
  });

  it("says plainly when there is no delivery history", async () => {
    mockApi(routes(fx.alertDeliveriesNone));
    const { container } = renderApp("/alerts");
    expect(await screen.findByText(/no alert has been sent to a destination yet/i)).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    await expectNoAxeViolations(container);
  });

  it("explains a 403: the page needs the alerts:admin permission, and does not redirect", async () => {
    mockApi((url) => (url.pathname === "/api/v1/alerts/deliveries" ? forbidden : routes()(url)));
    const { container, unmount } = renderApp("/alerts");
    const msg = await screen.findByRole("heading", { name: /this page needs the alerts:admin permission/i });
    const box = defined(msg.closest("section") ?? undefined, "message");
    expect(within(box).getByText(/does not have the scope "alerts:admin"/)).toBeInTheDocument();
    expect(within(box).getByText("emctl alerts history")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(nav.assign).not.toHaveBeenCalled();
    await expectNoAxeViolations(container);
    unmount();

    // The detail page explains it the same way.
    mockApi((url) => (url.pathname === "/api/v1/alerts/deliveries" ? forbidden : routes()(url)));
    renderApp(`/alerts/${fx.DELIVERY_FAILED}`);
    expect(
      await screen.findByRole("heading", { name: /this page needs the alerts:admin permission/i }),
    ).toBeInTheDocument();
  });

  it("shows the server's 404 for an unknown delivery", async () => {
    mockApi(routes());
    renderApp("/alerts/ffffffffffffffffffffffffffffffff");
    expect(await screen.findByRole("heading", { name: "Not found." })).toBeInTheDocument();
    expect(screen.getByText(/no delivery ffffffffffffffffffffffffffffffff/)).toBeInTheDocument();
  });

  it("says when more deliveries are recorded than shown, and counts unreadable lines", async () => {
    mockApi(routes({ ...fx.alertDeliveries, truncated: true, unreadableLines: 2 }));
    renderApp("/alerts");
    expect(await screen.findByText(/showing the newest 3 deliveries; more are recorded/i)).toBeInTheDocument();
    expect(screen.getByText(/2 lines of the delivery history could not be read/i)).toBeInTheDocument();
  });
});
