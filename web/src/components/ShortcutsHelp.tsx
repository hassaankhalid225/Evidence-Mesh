import { shortcutList } from "../lib/shortcuts";
import { usePrefs } from "../lib/prefs";
import { closeShortcuts, ui } from "../lib/ui";
import { Dialog } from "./Dialog";

export function Kbd({ children }: { children: string }) {
  return (
    <kbd className="inline-flex min-w-6 items-center justify-center rounded border border-border-strong bg-surface px-1.5 font-mono text-xs text-fg">
      {children}
    </kbd>
  );
}

/** The keyboard shortcuts help ("?", or the keyboard button in the top bar). */
export function ShortcutsHelp() {
  const open = ui.use().shortcuts;
  const prefs = usePrefs();
  return (
    <Dialog open={open} onClose={closeShortcuts} titleId="shortcuts-title" title="Keyboard shortcuts" wide>
      <div className="space-y-3 px-5 py-4">
        <p className="text-sm text-muted">
          {prefs.shortcuts
            ? "Single-key shortcuts are on. They never act while you type in a field; turn them off in Settings."
            : "Single-key shortcuts are off (Settings). Ctrl+K and Esc still work."}
        </p>
        <table className="w-full border-collapse text-sm">
          <caption className="sr-only">Keyboard shortcuts</caption>
          <thead>
            <tr>
              <th
                scope="col"
                className="em-cell border-b border-border text-left text-xs font-semibold text-muted uppercase"
              >
                Keys
              </th>
              <th
                scope="col"
                className="em-cell border-b border-border text-left text-xs font-semibold text-muted uppercase"
              >
                What it does
              </th>
            </tr>
          </thead>
          <tbody>
            {shortcutList().map((s) => (
              <tr key={s.keys.join("+") + s.what} className={s.single && !prefs.shortcuts ? "text-muted" : ""}>
                <td className="em-cell border-b border-border whitespace-nowrap">
                  <span className="inline-flex items-center gap-1">
                    {s.keys.map((k, i) => (
                      <span key={k + i} className="inline-flex items-center gap-1">
                        {i > 0 ? <span className="text-xs text-muted">{s.keys[0] === "g" ? "then" : "+"}</span> : null}
                        <Kbd>{k}</Kbd>
                      </span>
                    ))}
                  </span>
                </td>
                <td className="em-cell border-b border-border">
                  {s.what}
                  {s.single && !prefs.shortcuts ? " (off)" : ""}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Dialog>
  );
}
