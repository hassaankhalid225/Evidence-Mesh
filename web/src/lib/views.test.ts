import { describe, expect, it } from "vitest";
import { deleteView, loadViews, parseViews, saveView, VIEWS_KEY } from "./views";

describe("saved views", () => {
  it("drops malformed entries and non-string values", () => {
    expect(parseViews("nonsense")).toEqual({});
    expect(
      parseViews(
        JSON.stringify({
          "/runs": [{ name: "Failing", search: { verdict: "FAIL", n: 3 } }, { name: "", search: {} }, "x"],
          runs: [{ name: "no leading slash", search: {} }],
        }),
      ),
    ).toEqual({ "/runs": [{ name: "Failing", search: { verdict: "FAIL" } }] });
  });

  it("saves, replaces by name and deletes, in localStorage", () => {
    loadViews();
    saveView("/runs", "Failing", { verdict: "FAIL" });
    saveView("/runs", "Mail", { stream: "sim/mail/a/b" });
    saveView("/runs", "Failing", { verdict: "FAIL", limit: "100" });
    expect(loadViews()["/runs"]).toEqual([
      { name: "Mail", search: { stream: "sim/mail/a/b" } },
      { name: "Failing", search: { verdict: "FAIL", limit: "100" } },
    ]);
    expect(JSON.parse(window.localStorage.getItem(VIEWS_KEY) ?? "{}")["/runs"]).toHaveLength(2);
    deleteView("/runs", "Mail");
    deleteView("/runs", "Failing");
    expect(loadViews()["/runs"]).toBeUndefined();
  });
});
