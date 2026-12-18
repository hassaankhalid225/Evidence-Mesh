// The run detail's test plan (ADR-0026): the plan version pre-registered before seeding, check V23
// "Plan precedes seed", and a plan change since the stream's previous run.
import { screen, within } from "@testing-library/react";
import axe from "axe-core";
import { afterEach, describe, expect, it, vi } from "vitest";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const serve = (detail: unknown) => (url: URL) => {
  switch (url.pathname) {
    case "/api/v1/health":
      return { body: { status: "ok", version: "test", api: "v1" } };
    case "/api/v1/streams":
      return { body: fx.streams };
    case "/api/v1/heads":
      return { body: fx.headsNone };
    case `/api/v1/runs/${fx.RUN_FAIL}`:
      return { body: detail };
    default:
      return undefined;
  }
};

async function noAxe(container: HTMLElement) {
  const result = await axe.run(container, {
    rules: { "color-contrast": { enabled: false } },
  });
  expect(result.violations.map((v) => v.id)).toEqual([]);
}

async function planSection() {
  const heading = await screen.findByRole("heading", { name: "Test plan" });
  const section = heading.closest("section");
  if (!section) throw new Error("no section");
  return section;
}

afterEach(() => vi.unstubAllGlobals());

describe("Run detail: test plan", () => {
  it("shows the pre-registered plan version, V23 and the plan change", async () => {
    mockApi(
      serve({ ...fx.runDetailPreRegistered(true), run: fx.runDetail().run }),
    );
    const { container } = renderApp(`/runs/${fx.RUN_FAIL}`);
    const s = await planSection();
    expect(within(s).getByText("1.1.0")).toBeInTheDocument();
    expect(within(s).getByText("PASS")).toBeInTheDocument();
    expect(within(s).getByText("plan changed")).toBeInTheDocument();
    expect(within(s).getByRole("note")).toHaveTextContent(
      "Test plan 1.0.0 → 1.1.0",
    );
    expect(
      within(s).getByText(
        /seed record and ground truth match the pre-registration/,
      ),
    ).toBeInTheDocument();
    await noAxe(container);
  });

  it("shows a failed V23", async () => {
    mockApi(
      serve({
        ...fx.runDetailPreRegistered(false),
        run: fx.runDetail().run,
        planChanged: null,
      }),
    );
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const s = await planSection();
    expect(within(s).getByText("FAIL")).toBeInTheDocument();
    expect(within(s).getByText(/PLAN AFTER SEED/)).toBeInTheDocument();
    expect(within(s).queryByText("plan changed")).toBeNull();
  });

  it("says when the rule set does not pre-register the plan", async () => {
    mockApi(serve(fx.runDetail(true)));
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const s = await planSection();
    expect(
      within(s).getByText(/does not pre-register the plan before seeding/),
    ).toBeInTheDocument();
  });
});
