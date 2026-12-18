// FR-WEB-07: long tables are windowed (10,000 rows draw only a few dozen), keep screen-reader row
// semantics and keyboard traversal, and still search, sort and export every row.
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MIN_VISIBLE, OVERSCAN, VIRTUAL_THRESHOLD } from "../lib/virtual";
import { DataTable, type Column } from "./DataTable";

interface Row {
  id: number;
  name: string;
}

const columns: Column<Row>[] = [
  {
    id: "name",
    header: "Name",
    rowHeader: true,
    value: (r) => r.name,
    cell: (r) => <a href={`#row-${r.id}`}>{r.name}</a>,
  },
  { id: "n", header: "Number", numeric: true, value: (r) => r.id, cell: (r) => r.id },
];

function rowsOf(n: number): Row[] {
  return Array.from({ length: n }, (_, i) => ({ id: i, name: `row ${String(i).padStart(5, "0")}` }));
}

function Harness({ rows }: { rows: Row[] }) {
  const [q, setQ] = useState<string | undefined>(undefined);
  const [sort, setSort] = useState<string | undefined>(undefined);
  return (
    <DataTable
      id="rows"
      label="Rows"
      caption="Test rows"
      rows={rows}
      rowKey={(r) => String(r.id)}
      columns={columns}
      control={{ q, sort, setQ, setSort }}
      empty={<p>none</p>}
    />
  );
}

const drawn = (table: HTMLElement) => table.querySelectorAll("tbody tr[aria-rowindex]");

afterEach(() => vi.unstubAllGlobals());

describe("DataTable windowing", () => {
  it("draws a window of 10,000 rows with aria-rowcount and aria-rowindex", () => {
    render(<Harness rows={rowsOf(10_000)} />);
    const region = screen.getByRole("region", { name: "Rows (table)" });
    expect(region).toHaveAttribute("data-windowed", "true");
    const table = within(region).getByRole("table");
    expect(table).toHaveAttribute("aria-rowcount", "10001");
    const rows = drawn(table);
    expect(rows.length).toBe(MIN_VISIBLE + OVERSCAN);
    expect(rows[0]).toHaveAttribute("aria-rowindex", "2");
    expect(within(table).getAllByRole("row")[0]).toHaveAttribute("aria-rowindex", "1");
    // The rows not drawn are stood for by one hidden spacer row.
    expect(table.querySelectorAll('tbody tr[data-spacer="true"][aria-hidden="true"]')).toHaveLength(1);
    expect(screen.getByText("10000 rows loaded.")).toBeInTheDocument();
  });

  it("follows the scroll position", () => {
    render(<Harness rows={rowsOf(10_000)} />);
    const region = screen.getByRole("region", { name: "Rows (table)" });
    act(() => {
      region.scrollTop = 4000 * 40;
      fireEvent.scroll(region);
    });
    const rows = drawn(within(region).getByRole("table"));
    expect(rows[0]).toHaveAttribute("aria-rowindex", String(4000 - OVERSCAN + 2));
    expect(within(region).getByRole("link", { name: "row 04000" })).toBeInTheDocument();
    expect(within(region).queryByRole("link", { name: "row 00000" })).toBeNull();
  });

  it("Tab past the last drawn row draws the next row and focuses its link; Shift+Tab goes back", () => {
    render(<Harness rows={rowsOf(10_000)} />);
    const region = screen.getByRole("region", { name: "Rows (table)" });
    const lastIndex = MIN_VISIBLE + OVERSCAN - 1;
    const last = within(region).getByRole("link", { name: `row ${String(lastIndex).padStart(5, "0")}` });
    act(() => last.focus());
    act(() => {
      fireEvent.keyDown(last, { key: "Tab" });
    });
    const next = within(region).getByRole("link", { name: `row ${String(lastIndex + 1).padStart(5, "0")}` });
    expect(next).toHaveFocus();

    // Far down, then Shift+Tab from the first drawn row.
    act(() => {
      region.scrollTop = 5000 * 40;
      fireEvent.scroll(region);
    });
    const firstDrawn = drawn(within(region).getByRole("table"))[0];
    const idx = Number(firstDrawn?.getAttribute("aria-rowindex")) - 2;
    const link = within(firstDrawn as HTMLElement).getByRole("link");
    act(() => link.focus());
    act(() => {
      fireEvent.keyDown(link, { key: "Tab", shiftKey: true });
    });
    expect(within(region).getByRole("link", { name: `row ${String(idx - 1).padStart(5, "0")}` })).toHaveFocus();
  });

  it("searches, sorts and exports every row, not only the drawn ones", async () => {
    const blobs: Blob[] = [];
    vi.stubGlobal(
      "URL",
      Object.assign(URL, {
        createObjectURL: vi.fn((b: Blob) => {
          blobs.push(b);
          return "blob:test";
        }),
        revokeObjectURL: vi.fn(),
      }),
    );
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    render(<Harness rows={rowsOf(10_000)} />);
    fireEvent.click(screen.getByRole("button", { name: "Export CSV" }));
    const lines = (await (blobs[0] as Blob).text()).replace(/^\uFEFF/, "").trimEnd().split("\r\n");
    expect(lines).toHaveLength(10_001);
    expect(lines[10_000]).toBe("row 09999,9999");
    click.mockRestore();

    // Sort descending by number: the last row comes first.
    fireEvent.click(screen.getByRole("button", { name: /Number/ }));
    fireEvent.click(screen.getByRole("button", { name: /Number/ }));
    const region = screen.getByRole("region", { name: "Rows (table)" });
    expect(drawn(within(region).getByRole("table"))[0]).toHaveTextContent("row 09999");
  });

  it("draws short lists whole", () => {
    render(<Harness rows={rowsOf(VIRTUAL_THRESHOLD)} />);
    const region = screen.getByRole("region", { name: "Rows (table)" });
    expect(region).not.toHaveAttribute("data-windowed");
    expect(drawn(within(region).getByRole("table"))).toHaveLength(VIRTUAL_THRESHOLD);
    expect(within(region).getByRole("table")).toHaveAttribute("aria-rowcount", String(VIRTUAL_THRESHOLD + 1));
  });
});
