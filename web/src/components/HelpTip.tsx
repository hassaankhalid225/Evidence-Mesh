// Inline help: a small "?" button next to a term that shows its plain-language definition (a
// "toggletip": opened by click, Enter or Space, closed by Escape, a second press or a click
// elsewhere). The text is announced through a live region when it opens. Definitions come from
// src/lib/glossary.ts, the same text as the Getting started page.
import { Link } from "@tanstack/react-router";
import { useEffect, useId, useRef, useState } from "react";
import { GLOSSARY, type TermId } from "../lib/glossary";

export function HelpTip({ term, label }: { term: TermId; label?: string }) {
  const t = GLOSSARY[term];
  const [open, setOpen] = useState(false);
  const id = useId();
  const root = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);
  return (
    <span
      ref={root}
      className="em-no-print relative inline-flex align-middle"
      onKeyDown={(e) => {
        if (e.key === "Escape" && open) {
          e.stopPropagation();
          setOpen(false);
        }
      }}
    >
      <button
        type="button"
        aria-label={`What is ${label ?? t.term.toLowerCase()}?`}
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen((o) => !o)}
        className="inline-flex h-6 w-6 items-center justify-center rounded-full text-xs font-bold text-muted hover:bg-surface-2 hover:text-fg"
      >
        <span
          aria-hidden="true"
          className="inline-flex h-4 w-4 items-center justify-center rounded-full border border-current leading-none"
        >
          ?
        </span>
      </button>
      <span id={id} role="status">
        {open ? (
          <span className="absolute top-full left-0 z-30 mt-1 block w-72 max-w-[80vw] rounded-md border border-border bg-bg p-3 text-left text-sm font-normal tracking-normal text-fg normal-case shadow-pop">
            <span className="block font-semibold">{t.term}</span>
            <span className="mt-1 block text-muted">{t.short}</span>
            <Link to="/help" hash={`term-${t.id}`} className="mt-2 inline-block text-xs">
              More in Getting started
            </Link>
          </span>
        ) : null}
      </span>
    </span>
  );
}
