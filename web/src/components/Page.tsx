import type { ReactNode } from "react";

export function PageHeader({ title, children }: { title: ReactNode; children?: ReactNode }) {
  return (
    <div className="mb-6 space-y-2">
      <h1 id="page-title" tabIndex={-1} className="text-2xl font-bold tracking-tight focus:outline-none">
        {title}
      </h1>
      {children ? <div className="max-w-3xl text-sm text-muted">{children}</div> : null}
    </div>
  );
}

export function Section({
  title,
  id,
  children,
  actions,
}: {
  title: string;
  id: string;
  children: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <section aria-labelledby={id} className="mb-8">
      <div className="mb-3 flex flex-wrap items-baseline justify-between gap-2">
        <h2 id={id} className="text-lg font-semibold">
          {title}
        </h2>
        {actions}
      </div>
      {children}
    </section>
  );
}

/** A horizontally scrollable, keyboard-focusable region around a wide table. */
export function TableRegion({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div
      role="region"
      aria-label={`${label} (table)`}
      tabIndex={0}
      className="overflow-x-auto rounded-md border border-border"
    >
      {children}
    </div>
  );
}

export const th =
  "border-b border-border bg-surface px-3 py-2 text-left text-xs font-semibold uppercase tracking-wide text-muted";
export const td = "border-b border-border px-3 py-2 align-top text-sm";
export const tdNum = `${td} text-right tabular-nums`;
export const thNum = `${th} text-right`;

export function Empty({ children }: { children: ReactNode }) {
  return <p className="rounded-md border border-dashed border-border-strong p-4 text-sm text-muted">{children}</p>;
}

export const inputClass = "rounded border border-border-strong bg-bg px-2 py-1.5 text-sm text-fg";
export const buttonClass =
  "rounded border border-accent bg-accent px-3 py-1.5 text-sm font-semibold text-accent-fg hover:opacity-90";
export const secondaryButtonClass =
  "rounded border border-border-strong bg-bg px-3 py-1.5 text-sm font-medium text-fg no-underline hover:bg-surface-2";
