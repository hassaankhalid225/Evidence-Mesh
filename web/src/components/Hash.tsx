import { CopyButton } from "./CopyButton";

/** A hash or ID, shown in full (never shortened silently), wrapped where needed, with a copy button. */
export function Hash({
  value,
  empty = "none",
  copy = true,
  what = "value",
}: {
  value: string;
  empty?: string;
  copy?: boolean;
  /** What is copied, for the button's name ("Copy head hash"). */
  what?: string;
}) {
  if (!value) return <span className="text-muted">{empty}</span>;
  return (
    <span className="inline-flex max-w-full items-start gap-1">
      <code className="min-w-0 font-mono text-[0.8125rem] break-all">{value}</code>
      {copy ? <CopyButton value={value} what={what} /> : null}
    </span>
  );
}
