/** A hash or ID, shown in full (never shortened silently) and wrapped where needed. */
export function Hash({ value, empty = "none" }: { value: string; empty?: string }) {
  if (!value) return <span className="text-muted">{empty}</span>;
  return <code className="font-mono text-[0.8125rem] break-all">{value}</code>;
}
