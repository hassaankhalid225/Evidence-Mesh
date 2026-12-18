import { describe, expect, it } from "vitest";
import { indentJson } from "./jsonindent";

describe("indentJson", () => {
  it("indents without changing any token", () => {
    const raw = '{"id":"it-1","n":12345678901234567890,"f":1.50,"e":"a\\"b,c:{d}","x":[1,{"y":null}],"z":{}, "w": [ ]}';
    const out = indentJson(raw);
    expect(out).toBe(
      [
        "{",
        '  "id": "it-1",',
        '  "n": 12345678901234567890,',
        '  "f": 1.50,',
        '  "e": "a\\"b,c:{d}",',
        '  "x": [',
        "    1,",
        "    {",
        '      "y": null',
        "    }",
        "  ],",
        '  "z": {},',
        '  "w": []',
        "}",
      ].join("\n"),
    );
    // Removing the added whitespace outside strings gives back the input without its own.
    const squash = (s: string) => s.replace(/("(?:[^"\\]|\\.)*")|\s+/g, (_m, str: string | undefined) => str ?? "");
    expect(squash(out)).toBe(squash(raw));
  });

  it("keeps strings verbatim, including escapes and whitespace inside them", () => {
    expect(indentJson('{"a":"  x\\\\","b":"\\u00e9 \\n"}')).toBe('{\n  "a": "  x\\\\",\n  "b": "\\u00e9 \\n"\n}');
  });

  it("handles scalars and empty input", () => {
    expect(indentJson('"x"')).toBe('"x"');
    expect(indentJson("")).toBe("");
    expect(indentJson("[]")).toBe("[]");
  });
});
