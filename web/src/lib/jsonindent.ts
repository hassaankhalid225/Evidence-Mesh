// Indents JSON text for reading without parsing it: only whitespace between tokens changes.
//
// Raw provider JSON (GET /api/v1/drift/issues/raw) is shown exactly as the provider sent it, and
// JSON.parse + JSON.stringify would change it (large numbers lose digits, duplicate keys collapse,
// escapes are rewritten). This walks the text once, copies every token as written, drops the
// whitespace between tokens and puts each member and element on its own line. Empty objects and
// arrays stay "{}" and "[]". The input is the server's slice of a page that is valid JSON; text
// that is not JSON still comes out (tokens copied), only its layout may look odd.

export function indentJson(text: string, unit = "  "): string {
  let out = "";
  let depth = 0;
  let inString = false;
  let escaped = false;
  const newline = () => "\n" + unit.repeat(depth);
  for (let i = 0; i < text.length; i++) {
    const c = text.charAt(i);
    if (inString) {
      out += c;
      if (escaped) escaped = false;
      else if (c === "\\") escaped = true;
      else if (c === '"') inString = false;
      continue;
    }
    switch (c) {
      case '"':
        inString = true;
        out += c;
        break;
      case "{":
      case "[": {
        // An empty container stays on one line.
        let j = i + 1;
        while (j < text.length && " \t\r\n".includes(text.charAt(j))) j++;
        const close = c === "{" ? "}" : "]";
        if (text.charAt(j) === close) {
          out += c + close;
          i = j;
          break;
        }
        depth++;
        out += c + newline();
        break;
      }
      case "}":
      case "]":
        depth = Math.max(0, depth - 1);
        out += newline() + c;
        break;
      case ",":
        out += c + newline();
        break;
      case ":":
        out += ": ";
        break;
      case " ":
      case "\t":
      case "\r":
      case "\n":
        break; // whitespace between tokens (RFC 8259 §2)
      default:
        out += c;
    }
  }
  return out;
}
