import { describe, expect, it } from "vitest";
import { csvField, csvFileName, toCsv } from "./csv";

describe("CSV export", () => {
  it("quotes only when needed and doubles quotes (RFC 4180)", () => {
    expect(csvField("run_abc")).toBe("run_abc");
    expect(csvField('say "hi", ok')).toBe('"say ""hi"", ok"');
    expect(csvField("two\nlines")).toBe('"two\nlines"');
    expect(csvField(12)).toBe("12");
    expect(csvField(null)).toBe("");
  });

  it("neutralises spreadsheet formulas in text fields, not numbers", () => {
    expect(csvField("=HYPERLINK(\"x\")")).toBe("\"'=HYPERLINK(\"\"x\"\")\"");
    expect(csvField("+1")).toBe("'+1");
    expect(csvField("-cmd")).toBe("'-cmd");
    expect(csvField("@SUM(A1)")).toBe("'@SUM(A1)");
    expect(csvField(-3)).toBe("-3");
  });

  it("joins rows with CRLF and ends with one", () => {
    expect(toCsv(["Run", "Verdict"], [["run_a", "PASS"], ["run_b", "FAIL"]])).toBe(
      "Run,Verdict\r\nrun_a,PASS\r\nrun_b,FAIL\r\n",
    );
  });

  it("names the file after the table and the UTC time", () => {
    expect(csvFileName("drift issues", new Date("2026-12-16T17:11:49.5Z"))).toBe("drift-issues-20261216-171149.csv");
  });
});
