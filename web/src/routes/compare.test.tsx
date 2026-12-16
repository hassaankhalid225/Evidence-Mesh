import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const routes = (overrides: Record<string, () => { status?: number; body: unknown }> = {}) =>
  function route(url: URL) {
    const o = overrides[url.pathname];
    if (o) return o();
    switch (url.pathname) {
      case "/api/v1/health":
        return { body: { status: "ok", version: "test", api: "v1" } };
      case "/api/v1/streams":
        return { body: fx.streams };
      case "/api/v1/runs":
        return { body: { ...fx.runs, runs: [fx.runDetailPass().run, fx.runDetail().run], nextCursor: null } };
      case `/api/v1/runs/${fx.RUN_FAIL}`:
        return { body: fx.runDetail(true) };
      case `/api/v1/runs/${fx.RUN_PASS}`:
        return { body: fx.runDetailPass() };
      default:
        return undefined;
    }
  };

async function expectNoAxeViolations(container: HTMLElement) {
  // jsdom cannot compute colours; contrast is checked in the browser (E2E).
  const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

const compareUrl = (a: string, b: string) => `/runs/compare?a=${a}&b=${b}`;

describe("Compare runs (FR-EVD-04)", () => {
  it("shows every component of both runs, which differ, and the changed values", async () => {
    mockApi(routes());
    const { container } = renderApp(compareUrl(fx.RUN_FAIL, fx.RUN_PASS));
    const table = await screen.findByRole("table", {
      name: /configuration fingerprint components of run a and run b/i,
    });
    const rows = within(table).getAllByRole("row").slice(1);
    const cells = rows.map((r) =>
      within(r)
        .getAllByRole("cell")
        .map((c) => c.textContent),
    );
    const names = rows.map((r) => within(r).getByRole("rowheader").textContent);
    expect(names).toEqual(["buildDigest", "engine", "environment", "recipe", "ruleSet", "scopes"]);
    expect(cells.map((c) => c[0])).toEqual(["changed", "same", "same", "changed", "changed", "only in run B"]);
    // Hashes in full on both sides; "not recorded" where a run lacks the component.
    expect(within(rows[5] as HTMLElement).getByText("not recorded")).toBeInTheDocument();
    expect(
      within(rows[1] as HTMLElement).getAllByText("7949fcf82f39ad87e1717c4cf89b822c99a2f0dc2a6e37810e6731b4d64154e9"),
    ).toHaveLength(2);

    expect(screen.getByText("Configuration changed")).toBeInTheDocument();
    expect(screen.getByText(/4 components of 6 differ/)).toBeInTheDocument();

    // A known component: its values side by side.
    const ruleSet = screen.getByRole("table", { name: /value of component ruleSet/i });
    expect(within(ruleSet).getByText('"rs-1.1.0"')).toBeInTheDocument();
    expect(within(ruleSet).getByText('"rs-1.2.0"')).toBeInTheDocument();
    const recipe = screen.getByRole("table", { name: /value of component recipe/i });
    expect(within(recipe).getByText('"pageSize": 25,')).toBeInTheDocument();
    expect(within(recipe).getByText('"pageSize": 50,')).toBeInTheDocument();
    // An unknown component: only the hash.
    const bd = screen.getByRole("heading", { name: "Component buildDigest" });
    expect(bd.parentElement?.textContent).toMatch(/shows only the hash of this component/);
    // A component of one run only.
    const scopes = screen.getByRole("heading", { name: "Component scopes" });
    expect(scopes.parentElement?.textContent).toMatch(/Recorded for run B only/);
    // The differing components link to their section.
    expect(within(table).getByRole("link", { name: "ruleSet" })).toHaveAttribute("href", "#component-ruleSet");
    expect(within(table).queryByRole("link", { name: "engine" })).toBeNull();

    const compared = screen.getByRole("table", { name: /the two runs compared/i });
    expect(within(compared).getByRole("link", { name: fx.RUN_FAIL })).toHaveAttribute("href", `/runs/${fx.RUN_FAIL}`);
    expect(within(compared).getByRole("link", { name: fx.RUN_PASS })).toHaveAttribute("href", `/runs/${fx.RUN_PASS}`);
    expect(screen.getByRole("link", { name: "Swap A and B" })).toHaveAttribute(
      "href",
      compareUrl(fx.RUN_PASS, fx.RUN_FAIL),
    );
    await expectNoAxeViolations(container);
  });

  it("identical runs: same configuration, no value section", async () => {
    mockApi(routes());
    renderApp(compareUrl(fx.RUN_FAIL, fx.RUN_FAIL));
    expect(await screen.findByText("Same configuration")).toBeInTheDocument();
    expect(screen.getByText("Both sides are the same run.")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "What changed" })).toBeNull();
    expect(screen.queryByText("changed")).toBeNull();
  });

  it("does not compare when a manifest signature does not verify", async () => {
    const unsigned = { ...fx.runDetail(false), manifest: null };
    mockApi(routes({ [`/api/v1/runs/${fx.RUN_PASS}`]: () => ({ body: unsigned }) }));
    renderApp(compareUrl(fx.RUN_FAIL, fx.RUN_PASS));
    expect(await screen.findByText(/manifest signature of run B does not verify/)).toBeInTheDocument();
    expect(screen.getByText(/The pack of run B does not verify on this request/)).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: /fingerprint components/i })).toBeNull();
  });

  it("names the side whose run cannot be loaded", async () => {
    mockApi(
      routes({
        [`/api/v1/runs/${fx.RUN_PASS}`]: () => ({ status: 404, body: fx.problem("not-found", 404, "no such run") }),
      }),
    );
    renderApp(compareUrl(fx.RUN_FAIL, fx.RUN_PASS));
    expect(await screen.findByText(/^Run B/)).toBeInTheDocument();
    expect(screen.queryByText("Configuration changed")).toBeNull();
  });

  it("reports a malformed run ID and fetches nothing", async () => {
    const fetchMock = mockApi(routes());
    const { container } = renderApp(`/runs/compare?a=${fx.RUN_FAIL}&b=nonsense`);
    expect(await screen.findByText(/“nonsense” is not a run ID/)).toBeInTheDocument();
    expect(screen.getByLabelText("Run B")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByLabelText("Run A")).toHaveValue(fx.RUN_FAIL);
    expect(fetchMock.mock.calls.map((c) => String(c[0])).some((u) => u.startsWith("/api/v1/runs/"))).toBe(false);
    await expectNoAxeViolations(container);
  });

  it("the form opens the comparison of the two IDs entered", async () => {
    mockApi(routes());
    const { history } = renderApp("/runs/compare");
    expect(await screen.findByText(/Choose two runs/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Run A"), { target: { value: ` ${fx.RUN_FAIL} ` } });
    fireEvent.change(screen.getByLabelText("Run B"), { target: { value: fx.RUN_PASS } });
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    await waitFor(() => expect(history.location.search).toBe(`?a=${fx.RUN_FAIL}&b=${fx.RUN_PASS}`));
    expect(await screen.findByText("Configuration changed")).toBeInTheDocument();
  });

  it("runs list: tick two runs, compare them in ledger order", async () => {
    mockApi(routes());
    const { container } = renderApp("/runs");
    const pass = await screen.findByRole("checkbox", { name: `Compare ${fx.RUN_PASS}` });
    const fail = screen.getByRole("checkbox", { name: `Compare ${fx.RUN_FAIL}` });
    expect(screen.getByText(/^Tick two runs to compare/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Compare selected runs" })).toBeNull();
    fireEvent.click(pass);
    expect(screen.getByText(/1 run ticked/)).toBeInTheDocument();
    fireEvent.click(fail);
    const link = screen.getByRole("link", { name: "Compare selected runs" });
    // RUN_FAIL was recorded before RUN_PASS (ledger entry 12, then 14), so it is run A.
    expect(link).toHaveAttribute("href", compareUrl(fx.RUN_FAIL, fx.RUN_PASS));
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByRole("button", { name: "Clear selection" }));
    expect(pass).not.toBeChecked();
    expect(fail).not.toBeChecked();
  });

  it("run detail links to a comparison with that run as run A", async () => {
    mockApi(routes());
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const link = await screen.findByRole("link", { name: "Compare with another run" });
    expect(link).toHaveAttribute("href", `/runs/compare?a=${fx.RUN_FAIL}`);
    expect(screen.getByText("(5 components)")).toBeInTheDocument();
  });
});
