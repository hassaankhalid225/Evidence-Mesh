// The organisation slot of the top bar (ADR-0018). On a server with several organisations it
// names the caller's organisation; a signed-in person named by several organisations' roles files
// can switch, which signs them in again bound to the chosen organisation (the credential, never a
// request parameter, selects the data). Nothing is shown on a single-store server.
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import type { Me, MeOrganisation } from "../api/client";
import { meQuery } from "../api/queries";
import { nav as browser, switchOrganisationUrl } from "../lib/auth";
import { toolButtonClass } from "./Page";

/** The caller's organisation on a server with several organisations; undefined otherwise. */
export function organisationOf(me: Me | undefined): MeOrganisation | undefined {
  return me && me.method !== "none" ? me.organisation : undefined;
}

const OrgMark = ({ name }: { name: string }) => (
  <span
    aria-hidden="true"
    className="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-accent-soft text-xs font-semibold text-accent"
  >
    {name.trim().charAt(0).toUpperCase() || "?"}
  </span>
);

export function OrgSwitcher() {
  const me = useQuery(meQuery());
  const [choice, setChoice] = useState<string | null>(null);
  const org = organisationOf(me.data);
  if (!org) return null;
  const options = me.data?.method === "session" ? (me.data.organisations ?? []) : [];
  if (options.length < 2) {
    return (
      <span className="flex min-w-0 items-center gap-2 text-sm">
        <OrgMark name={org.name} />
        <span className="min-w-0">
          Organisation: <strong className="break-all">{org.name}</strong>
        </span>
      </span>
    );
  }
  const selected = choice ?? org.id;
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      <OrgMark name={org.name} />
      <label className="flex items-center gap-2">
        <span className="sr-only sm:not-sr-only">Organisation</span>
        <select
          className="min-h-8 rounded-md border border-border-strong bg-bg px-2 py-1 text-sm text-fg"
          value={selected}
          onChange={(e) => setChoice(e.target.value)}
        >
          {options.map((o) => (
            <option key={o.id} value={o.id}>
              {o.name}
            </option>
          ))}
        </select>
      </label>
      <button
        type="button"
        disabled={selected === org.id}
        className={toolButtonClass}
        onClick={() => browser.assign(switchOrganisationUrl(selected))}
      >
        Switch (signs in again)
      </button>
    </div>
  );
}
