// A disclosure button with a small panel (column chooser, saved views). The panel closes with
// Escape (focus back on the button) or a click outside it. Not modal: Tab moves on normally.
import { useEffect, useId, useRef, useState, type ReactNode } from "react";

export function Popover({
  label,
  icon,
  children,
  buttonClassName,
  align = "right",
  panelLabel,
}: {
  label: ReactNode;
  icon?: ReactNode;
  children: (close: () => void) => ReactNode;
  buttonClassName: string;
  align?: "left" | "right";
  /** The panel's accessible name. */
  panelLabel: string;
}) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);
  // Closing from inside the panel (Escape, a chosen item) returns focus to the button. Found by
  // id, not through a ref: close is handed to the panel's render function.
  const close = () => {
    setOpen(false);
    document.getElementById(`${id}-button`)?.focus();
  };
  return (
    <div
      ref={root}
      className="relative"
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          close();
        }
      }}
    >
      <button
        id={`${id}-button`}
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen((o) => !o)}
        className={buttonClassName}
      >
        {icon}
        {label}
      </button>
      <div
        id={id}
        role="group"
        aria-label={panelLabel}
        hidden={!open}
        className={`absolute top-full z-20 mt-1.5 w-72 max-w-[calc(100vw-2rem)] rounded-lg border border-border bg-bg p-3 text-sm text-fg shadow-pop ${
          align === "right" ? "right-0" : "left-0"
        }`}
      >
        {open ? children(close) : null}
      </div>
    </div>
  );
}
