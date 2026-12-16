// Page building blocks: header, sections (cards), tables, empty states, form controls. Class
// names use the design tokens of src/index.css (docs/product/03-DESIGN-SYSTEM.md).
import type { ReactNode } from "react";
import { InfoIcon } from "./icons";

/**
 * The page header: the h1 (focused after client-side navigation, id "page-title"), a one-line
 * summary, the longer explanation, and the page's own actions on the right.
 */
export function PageHeader({
  title,
  summary,
  actions,
  eyebrow,
  help,
  children,
}: {
  title: ReactNode;
  /** An inline help button (HelpTip), shown after the heading, outside it. */
  help?: ReactNode;
  /** One plain sentence: what this page shows. */
  summary?: ReactNode;
  actions?: ReactNode;
  /** A small label above the title (for example the kind of record). */
  eyebrow?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="mb-6 flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="min-w-0 max-w-4xl flex-1 space-y-1.5">
        {eyebrow ? <p className="text-xs font-semibold tracking-wide text-muted uppercase">{eyebrow}</p> : null}
        <div className="flex items-center gap-1.5">
          <h1
            id="page-title"
            tabIndex={-1}
            className="text-2xl leading-tight font-semibold tracking-tight text-fg focus:outline-none"
          >
            {title}
          </h1>
          {help}
        </div>
        {summary ? <p className="text-base text-fg">{summary}</p> : null}
        {children ? <div className="max-w-3xl space-y-2 text-sm text-muted">{children}</div> : null}
      </div>
      {actions ? <div className="em-no-print flex flex-wrap items-center gap-2">{actions}</div> : null}
    </div>
  );
}

/** A titled section of a page, drawn as a card. */
export function Section({
  title,
  id,
  children,
  actions,
  description,
  help,
  plain = false,
}: {
  title: string;
  id: string;
  children: ReactNode;
  actions?: ReactNode;
  description?: ReactNode;
  /** An inline help button (HelpTip), shown after the heading, outside it. */
  help?: ReactNode;
  /** No card frame (for sections that are only a table or a list of cards). */
  plain?: boolean;
}) {
  return (
    <section
      aria-labelledby={id}
      className={plain ? "mb-(--em-gap)" : "mb-(--em-gap) rounded-lg border border-border bg-bg p-5 shadow-card"}
    >
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="flex items-center gap-1">
            <h2 id={id} className="text-base font-semibold text-fg">
              {title}
            </h2>
            {help}
          </div>
          {description ? <p className="mt-0.5 max-w-3xl text-sm text-muted">{description}</p> : null}
        </div>
        {actions ? <div className="em-no-print flex flex-wrap items-center gap-2">{actions}</div> : null}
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
      className="overflow-x-auto rounded-lg border border-border bg-bg shadow-card [&_tbody_tr:hover]:bg-surface [&_tbody_tr:last-child>*]:border-b-0"
    >
      {children}
    </div>
  );
}

export const th =
  "em-cell border-b border-border bg-surface text-left align-bottom text-xs font-semibold tracking-wide whitespace-nowrap text-muted uppercase";
export const td = "em-cell border-b border-border align-top text-sm";
export const tdNum = `${td} text-right tabular-nums`;
export const thNum = `${th} text-right`;

/**
 * An empty state: what is (not) there, and what to do next. The message is the child; `title`
 * and `action` are optional.
 */
export function Empty({ children, title, action }: { children: ReactNode; title?: string; action?: ReactNode }) {
  return (
    <div className="flex items-start gap-3 rounded-lg border border-dashed border-border-strong bg-bg p-4 text-sm text-muted">
      <InfoIcon className="mt-0.5 h-5 w-5 text-muted" />
      <div className="min-w-0 space-y-2">
        {title ? <p className="font-semibold text-fg">{title}</p> : null}
        <div>{children}</div>
        {action ? <div className="flex flex-wrap gap-2 pt-1">{action}</div> : null}
      </div>
    </div>
  );
}

/** A card with no heading (for groups of fields or a toolbar). */
export const cardClass = "rounded-lg border border-border bg-bg shadow-card";

/** A filter bar: the server-side filters of a list. */
export const filterBarClass =
  "mb-4 flex flex-wrap items-end gap-3 rounded-lg border border-border bg-bg p-4 shadow-card";

export const inputClass =
  "min-h-9 rounded-md border border-border-strong bg-bg px-2.5 py-1.5 text-sm text-fg placeholder:text-muted";
export const labelClass = "text-xs font-semibold text-fg";

const buttonBase =
  "inline-flex min-h-9 items-center justify-center gap-1.5 rounded-md px-3.5 py-1.5 text-sm no-underline disabled:cursor-not-allowed disabled:opacity-60";
export const buttonClass = `${buttonBase} border border-accent bg-accent font-semibold text-accent-fg shadow-card hover:opacity-90`;
export const secondaryButtonClass = `${buttonBase} border border-border-strong bg-bg font-medium text-fg hover:bg-surface-2`;
/** A small icon-and-text button for toolbars (at least 32 px tall: WCAG 2.5.8 asks 24). */
export const toolButtonClass =
  "inline-flex min-h-8 items-center gap-1.5 rounded-md border border-border-strong bg-bg px-2.5 py-1 text-sm font-medium text-fg no-underline hover:bg-surface-2 disabled:cursor-not-allowed disabled:opacity-60";
/** A borderless icon button (at least 24 by 24 px). */
export const iconButtonClass =
  "inline-flex min-h-6 min-w-6 items-center justify-center rounded-md p-1 text-muted hover:bg-surface-2 hover:text-fg";

/** Key-value fields (a definition list). */
export function Fields({ children }: { children: ReactNode }) {
  return <dl className="grid gap-x-6 gap-y-2.5 text-sm sm:grid-cols-[max-content_1fr]">{children}</dl>;
}

export function Field({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <>
      <dt className="font-medium text-muted">{label}</dt>
      <dd className="min-w-0 text-fg">{children}</dd>
    </>
  );
}

/** Summary tiles (counts). */
export function Tiles({
  tiles,
}: {
  tiles: { label: string; value: ReactNode; hint?: ReactNode; tone?: "fail" | "warn" }[];
}) {
  return (
    <dl className="mb-(--em-gap) grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
      {tiles.map((t) => (
        <div
          key={t.label}
          className={`rounded-lg border bg-bg p-4 shadow-card ${
            t.tone === "fail" ? "border-fail-border" : t.tone === "warn" ? "border-warn-border" : "border-border"
          }`}
        >
          <dt className="text-xs font-medium text-muted">{t.label}</dt>
          <dd className="mt-1 text-2xl font-semibold tabular-nums text-fg">{t.value}</dd>
          {t.hint ? <dd className="mt-1 text-xs text-muted">{t.hint}</dd> : null}
        </div>
      ))}
    </dl>
  );
}
