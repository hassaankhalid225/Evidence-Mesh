// A modal dialog on the native <dialog> element: the browser makes the rest of the page inert,
// keeps focus inside, closes it with Escape and returns focus to where it was. The content is
// rendered only while open.
import { useEffect, useRef, type ReactNode } from "react";
import { CloseIcon } from "./icons";
import { iconButtonClass } from "./Page";

export function Dialog({
  open,
  onClose,
  titleId,
  title,
  children,
  wide = false,
  hideTitle = false,
  placement = "center",
}: {
  open: boolean;
  onClose: () => void;
  titleId: string;
  title: string;
  children: ReactNode;
  wide?: boolean;
  /** The title is still the dialog's accessible name, but only for screen readers. */
  hideTitle?: boolean;
  placement?: "center" | "top";
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) {
      // jsdom has no showModal; the attribute is enough there.
      if (typeof d.showModal === "function") d.showModal();
      else d.setAttribute("open", "");
    } else if (!open && d.open) {
      if (typeof d.close === "function") d.close();
      else d.removeAttribute("open");
    }
  }, [open]);
  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          onClose();
        }
      }}
      onClick={(e) => {
        // A click on the backdrop (the dialog element itself, outside its content) closes it.
        if (e.target === ref.current) onClose();
      }}
      className={`${placement === "top" ? "mt-[10vh] mb-auto" : "m-auto"} mx-auto max-h-[80vh] ${
        wide ? "w-[min(44rem,calc(100vw-2rem))]" : "w-[min(36rem,calc(100vw-2rem))]"
      } overflow-hidden rounded-lg border border-border bg-bg p-0 text-fg shadow-modal`}
    >
      {open ? (
        <div className="flex max-h-[80vh] flex-col">
          <div
            className={
              hideTitle ? "sr-only" : "flex items-center justify-between gap-3 border-b border-border px-5 py-3"
            }
          >
            <h2 id={titleId} className="text-base font-semibold">
              {title}
            </h2>
            {hideTitle ? null : (
              <button type="button" className={iconButtonClass} onClick={onClose} aria-label="Close">
                <CloseIcon className="h-5 w-5" />
              </button>
            )}
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
        </div>
      ) : null}
    </dialog>
  );
}
