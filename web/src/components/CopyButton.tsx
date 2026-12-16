import { useState } from "react";
import { toast } from "../lib/toast";
import { CheckIcon, CopyIcon } from "./icons";

/** Copies a value (an ID, a hash, a command) and confirms with a toast. */
export function CopyButton({ value, what, className = "" }: { value: string; what: string; className?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      aria-label={`Copy ${what}`}
      title={`Copy ${what}`}
      className={`em-no-print inline-flex h-6 min-w-6 shrink-0 items-center justify-center rounded-md align-middle text-muted hover:bg-surface-2 hover:text-fg ${className}`}
      onClick={() => {
        const ok = () => {
          setDone(true);
          toast(`Copied ${what}.`);
          setTimeout(() => setDone(false), 1500);
        };
        const fail = () => toast(`Could not copy the ${what}: the browser refused clipboard access.`, "error");
        if (!navigator.clipboard) return fail();
        navigator.clipboard.writeText(value).then(ok, fail);
      }}
    >
      {done ? <CheckIcon className="h-3.5 w-3.5" /> : <CopyIcon className="h-3.5 w-3.5" />}
    </button>
  );
}
