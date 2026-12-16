// Toolbar controls of list pages: page size and saved views.
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { useState } from "react";
import { PAGE_SIZES, type PageSize } from "../lib/prefs";
import { toast } from "../lib/toast";
import { deleteView, saveView, useViews } from "../lib/views";
import { BookmarkIcon, CloseIcon } from "./icons";
import { inputClass, toolButtonClass } from "./Page";
import { Popover } from "./Popover";

/**
 * Items per request to the server. Changing it starts the list again from the first page. `label`
 * names it when a page has more than one list ("Issues per page", "Events per page").
 */
export function PageSizeSelect({
  value,
  onChange,
  id,
  label = "Per page",
}: {
  value: PageSize;
  onChange: (v: PageSize) => void;
  id: string;
  label?: string;
}) {
  return (
    <label htmlFor={id} className="flex items-center gap-1.5 text-sm text-muted">
      <span>{label}</span>
      <select
        id={id}
        value={value}
        onChange={(e) => onChange(Number(e.target.value) as PageSize)}
        className="min-h-8 rounded-md border border-border-strong bg-bg px-2 py-1 text-sm text-fg"
      >
        {PAGE_SIZES.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </select>
    </label>
  );
}

/** Named filter presets of this page, saved in this browser. */
export function SavedViews({ page }: { page: string }) {
  const all = useViews();
  const list = all[page] ?? [];
  const navigate = useNavigate();
  const location = useRouterState({ select: (s) => s.location });
  const [name, setName] = useState("");
  const current = Object.fromEntries(
    Object.entries(location.search as Record<string, unknown>)
      .filter(([k, v]) => v !== undefined && v !== "" && k !== "cursor" && k !== "before")
      .map(([k, v]) => [k, String(v)]),
  );
  return (
    <Popover
      label={`Views${list.length > 0 ? ` (${list.length})` : ""}`}
      icon={<BookmarkIcon />}
      buttonClassName={toolButtonClass}
      panelLabel="Saved views"
      align="left"
    >
      {(close) => (
        <div className="space-y-3">
          <p className="text-xs font-semibold text-muted uppercase">Saved views of this page</p>
          {list.length === 0 ? (
            <p className="text-sm text-muted">None yet. Save the filters, search and sort you use often.</p>
          ) : (
            <ul className="space-y-1">
              {list.map((v) => (
                <li key={v.name} className="flex items-center gap-1">
                  <button
                    type="button"
                    className="min-h-8 flex-1 truncate rounded-md px-2 text-left text-sm hover:bg-surface-2"
                    onClick={() => {
                      void navigate({ to: page as "/", search: v.search as never });
                      close();
                    }}
                  >
                    {v.name}
                  </button>
                  <button
                    type="button"
                    aria-label={`Delete saved view ${v.name}`}
                    className="inline-flex h-8 w-8 items-center justify-center rounded-md text-muted hover:bg-surface-2 hover:text-fg"
                    onClick={() => {
                      deleteView(page, v.name);
                      toast(`Deleted the view “${v.name}”.`, "info");
                    }}
                  >
                    <CloseIcon className="h-4 w-4" />
                  </button>
                </li>
              ))}
            </ul>
          )}
          <form
            className="space-y-2 border-t border-border pt-3"
            onSubmit={(e) => {
              e.preventDefault();
              const n = name.trim();
              if (!n) return;
              saveView(page, n, current);
              setName("");
              toast(`Saved the view “${n}”.`);
            }}
          >
            <label className="block text-xs font-semibold" htmlFor={`view-name-${page}`}>
              Save the current view as
            </label>
            <div className="flex gap-2">
              <input
                id={`view-name-${page}`}
                type="text"
                maxLength={80}
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Failing mail runs"
                className={`${inputClass} min-w-0 flex-1`}
              />
              <button type="submit" className={toolButtonClass} disabled={name.trim() === ""}>
                Save
              </button>
            </div>
            <p className="text-xs text-muted">
              {Object.keys(current).length === 0
                ? "No filter is set: the view opens the page as it is by default."
                : `Keeps: ${Object.entries(current)
                    .map(([k, v]) => `${k}=${v}`)
                    .join(", ")}`}
            </p>
          </form>
        </div>
      )}
    </Popover>
  );
}
