// Route code splitting: every page is a lazily loaded chunk (src/router.tsx), with the page
// skeleton while a slow chunk loads. The page tests (routes/*.test.tsx) render every page through
// the lazy components; these tests check the wiring itself.
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import { RoutePending } from "./components/QueryView";
import { createAppRouter } from "./router";
import axe from "axe-core";

describe("route code splitting", () => {
  it("every page except Not found is loaded on first use (a lazy component with preload)", () => {
    const router = createAppRouter(createMemoryHistory({ initialEntries: ["/"] }));
    const pages = Object.values(router.routesById).filter((r) => !r.isRoot);
    expect(pages.length).toBeGreaterThanOrEqual(14);
    for (const r of pages) {
      const component = r.options.component as { preload?: unknown } | undefined;
      expect(typeof component?.preload, `route ${r.id}`).toBe("function");
    }
    // Not found stays in the main chunk, so it renders even when chunks cannot be fetched.
    const notFound = router.routesById.__root__.options.notFoundComponent as { preload?: unknown } | undefined;
    expect(notFound?.preload).toBeUndefined();
  });

  it("the placeholder of a loading page says so and matches the page skeletons", async () => {
    const { container } = render(<RoutePending />);
    expect(screen.getByRole("status")).toHaveTextContent("Loading this page…");
    expect(container.querySelectorAll(".em-skeleton").length).toBeGreaterThan(3);
    // jsdom cannot compute colours; contrast is checked in the browser (see README.md).
    const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
    expect(result.violations.map((v) => v.id)).toEqual([]);
  });
});
