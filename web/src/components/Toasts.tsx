import { toasts } from "../lib/toast";
import { CheckIcon, FailIcon, InfoIcon } from "./icons";

/** The toast area: always in the document (so screen readers know the live region). */
export function Toasts() {
  const all = toasts.use();
  return (
    <div
      role="status"
      aria-live="polite"
      aria-label="Notifications"
      className="em-no-print pointer-events-none fixed right-4 bottom-4 z-50 flex w-[min(22rem,calc(100vw-2rem))] flex-col gap-2"
    >
      {all.map((t) => (
        <p
          key={t.id}
          className={`flex items-start gap-2 rounded-lg border bg-bg px-3.5 py-2.5 text-sm text-fg shadow-pop ${
            t.tone === "error" ? "border-fail-border" : t.tone === "info" ? "border-info-border" : "border-pass-border"
          }`}
        >
          {t.tone === "error" ? (
            <FailIcon className="mt-0.5 h-4 w-4 text-fail-fg" />
          ) : t.tone === "info" ? (
            <InfoIcon className="mt-0.5 h-4 w-4 text-info-fg" />
          ) : (
            <CheckIcon className="mt-0.5 h-4 w-4 text-pass-fg" />
          )}
          <span>{t.message}</span>
        </p>
      ))}
    </div>
  );
}
