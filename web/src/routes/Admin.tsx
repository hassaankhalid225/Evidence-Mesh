// Administration (PRD F-WEB-06, F-WEB-05, F-ADM-08; ADR-0023): auditor grants, alert routes, a link
// to the signing keys, the audit log export and a read-only roles view. Each section and page is
// offered only with its permission (GET /api/v1/me), and the server checks the permission again on
// every request. Every change is recorded in the server's audit log. Secrets are write-only: a
// webhook URL is never shown again, a grant token only once.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useId, useState, type FormEvent, type ReactNode } from "react";
import {
  admin,
  ApiError,
  AUDIT_EXPORT_URL,
  type AlertRoute,
  type AlertRouteInput,
  type AlertTestResult,
  type AuditorGrant,
  type AuditorGrantCreated,
  type AuditorGrantInput,
  type RolesView,
} from "../api/client";
import { alertRoutesQuery, grantsQuery, keys, meQuery, rolesQuery } from "../api/queries";
import { Badge, type Tone } from "../components/Badge";
import { CopyButton } from "../components/CopyButton";
import { Dialog } from "../components/Dialog";
import {
  buttonClass,
  Empty,
  inputClass,
  labelClass,
  PageHeader,
  secondaryButtonClass,
  Section,
  TableRegion,
  td,
  th,
} from "../components/Page";
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { Time } from "../components/Time";
import { plural } from "../lib/format";
import { ADMIN_PERMS } from "../lib/nav";
import { toast } from "../lib/toast";

/** The caller's permissions (none while /me loads or when it fails). */
function usePermissions(): { perms: readonly string[]; loaded: boolean } {
  const me = useQuery(meQuery());
  return { perms: me.data?.permissions ?? [], loaded: me.isFetched };
}

const dangerButtonClass =
  "inline-flex min-h-9 items-center justify-center gap-1.5 rounded-md border border-fail-border bg-fail-bg px-3.5 py-1.5 text-sm font-semibold text-fail-fg hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-60";
const smallButtonClass =
  "inline-flex min-h-8 items-center rounded-md border border-border-strong bg-bg px-2.5 py-1 text-sm font-medium text-fg hover:bg-surface-2 disabled:cursor-not-allowed disabled:opacity-60";

/** A form field: label, control, an optional hint tied to the control with aria-describedby. */
function FormField({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: ReactNode;
  children: (ids: { id: string; describedBy: string | undefined }) => ReactNode;
}) {
  const id = useId();
  const hintId = `${id}-hint`;
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className={labelClass}>
        {label}
      </label>
      {children({ id, describedBy: hint ? hintId : undefined })}
      {hint ? (
        <p id={hintId} className="text-xs text-muted">
          {hint}
        </p>
      ) : null}
    </div>
  );
}

/** A confirmation dialog for a change that cannot be undone from here. */
function ConfirmDialog({
  open,
  title,
  children,
  confirmLabel,
  busy,
  error,
  danger = false,
  onConfirm,
  onClose,
}: {
  open: boolean;
  title: string;
  children: ReactNode;
  confirmLabel: string;
  busy: boolean;
  error: unknown;
  danger?: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  return (
    <Dialog open={open} onClose={onClose} titleId={titleId} title={title}>
      <div className="space-y-4 p-5 text-sm">
        <div className="space-y-2">{children}</div>
        {error ? <ProblemAlert error={error} /> : null}
        <div className="flex flex-wrap justify-end gap-2">
          <button type="button" className={secondaryButtonClass} onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button
            type="button"
            className={danger ? dangerButtonClass : buttonClass}
            onClick={onConfirm}
            disabled={busy}
          >
            {busy ? "Working…" : confirmLabel}
          </button>
        </div>
      </div>
    </Dialog>
  );
}

/** Splits a comma- or line-separated list; blanks dropped. */
function splitList(s: string): string[] {
  return s
    .split(/[\n,]/)
    .map((v) => v.trim())
    .filter((v) => v !== "");
}

function NoPermission({ perm, what }: { perm: string; what: string }) {
  return (
    <Empty title={`You cannot manage ${what}.`}>
      This needs the permission <code className="font-mono">{perm}</code>, which your role on this server does not
      give. Ask the server&apos;s operator if you need it.
    </Empty>
  );
}

function NotConfigured({ error, children }: { error: unknown; children: ReactNode }) {
  if (error instanceof ApiError && error.problemName === "not-configured") {
    return <Empty title="Not set up on this server.">{children}</Empty>;
  }
  return <ProblemAlert error={error} />;
}

// --- Administration overview -----------------------------------------------------------------

function RolesTable({ roles }: { roles: RolesView }) {
  return (
    <div className="space-y-4">
      <TableRegion label="People and their roles">
        <table className="w-full border-collapse">
          <caption className="sr-only">People named in the roles file and their roles</caption>
          <thead>
            <tr>
              <th scope="col" className={th}>
                Person
              </th>
              <th scope="col" className={th}>
                Matched by
              </th>
              <th scope="col" className={th}>
                Role
              </th>
            </tr>
          </thead>
          <tbody>
            {roles.people.map((p) => (
              <tr key={`${p.subject ?? ""}|${p.email ?? ""}`}>
                <td className={`${td} font-mono`}>{p.subject ?? p.email}</td>
                <td className={td}>{p.subject ? "subject" : "email"}</td>
                <td className={td}>{p.role}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableRegion>
      <TableRegion label="What each role may do">
        <table className="w-full border-collapse">
          <caption className="sr-only">Permissions of each role (PRD RBAC matrix, ADR-0013)</caption>
          <thead>
            <tr>
              <th scope="col" className={th}>
                Role
              </th>
              <th scope="col" className={th}>
                Permissions
              </th>
            </tr>
          </thead>
          <tbody>
            {roles.roles.map((r) => (
              <tr key={r.role}>
                <th scope="row" className={`${td} text-left font-medium`}>
                  {r.role}
                </th>
                <td className={td}>
                  {r.permissions.length === 0 ? (
                    <span className="text-muted">none (an auditor grant opens named runs only)</span>
                  ) : (
                    <span className="flex flex-wrap gap-1">
                      {r.permissions.map((p) => (
                        <code key={p} className="rounded bg-surface-2 px-1 font-mono text-xs">
                          {p}
                        </code>
                      ))}
                    </span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableRegion>
    </div>
  );
}

function RolesSection() {
  const q = useQuery(rolesQuery());
  return (
    <Section
      title="Roles"
      id="admin-roles"
      description="Read only. Roles are kept in the server's roles file and edited on the server host; changes apply on the next request."
    >
      <QueryView query={q} label="the roles">
        {(roles) => <RolesTable roles={roles} />}
      </QueryView>
    </Section>
  );
}

export function AdministrationPage() {
  const { perms, loaded } = usePermissions();
  const has = (p: string) => perms.includes(p);
  const any = ADMIN_PERMS.some(has);
  return (
    <>
      <PageHeader
        title="Administration"
        summary="Auditor access, alert routes, signing keys, the audit log and roles for this server."
      >
        <p>
          Each section is shown only when your role allows it, and the server checks the permission again on every
          request. Every change made here is recorded in the server&apos;s tamper-evident audit log.
        </p>
      </PageHeader>
      {loaded && !any ? (
        <Empty title="Your role has no administration rights on this server.">
          Administration needs one of <code className="font-mono">{ADMIN_PERMS.join(", ")}</code>. Ask the server&apos;s
          operator if you need them.
        </Empty>
      ) : null}
      {has("auditors:grant") ? (
        <Section
          title="Auditor grants"
          id="admin-grants"
          description="Give an External Auditor read access to named runs until an expiry date, and revoke it."
          actions={
            <Link to="/admin/grants" className={secondaryButtonClass}>
              Manage auditor grants
            </Link>
          }
        >
          <GrantSummary />
        </Section>
      ) : null}
      {has("alerts:admin") ? (
        <Section
          title="Alert routes"
          id="admin-alert-routes"
          description="Which alerts go to which webhook, chat channel or email address, with a test-send."
          actions={
            <Link to="/admin/alert-routes" className={secondaryButtonClass}>
              Manage alert routes
            </Link>
          }
        >
          <RouteSummary />
        </Section>
      ) : null}
      {has("read") ? (
        <Section
          title="Signing keys"
          id="admin-keys"
          description="The publisher's signed key history, checked by the server. Keys are added, retired and revoked with emctl on the signing host."
          actions={
            <Link to="/keys" className={secondaryButtonClass}>
              Open signing keys
            </Link>
          }
        >
          <p className="text-sm text-muted">Read only here: signing keys never leave the signing host.</p>
        </Section>
      ) : null}
      {has("audit:read") ? (
        <Section
          title="Audit log"
          id="admin-audit"
          description="Every request, sign-in and change on this server. The export carries a tree head signed now; check it offline with emverify audit."
          actions={
            <>
              <Link to="/audit" className={secondaryButtonClass}>
                Open the audit log
              </Link>
              <a href={AUDIT_EXPORT_URL} download className={buttonClass}>
                Export the audit log
              </a>
            </>
          }
        >
          <p className="text-sm text-muted">
            The export is recorded in the log too. Without an audit signing key on the server it answers with an error.
          </p>
        </Section>
      ) : null}
      {has("users:admin") ? <RolesSection /> : null}
    </>
  );
}

function GrantSummary() {
  const q = useQuery(grantsQuery());
  if (q.isError) {
    return <NotConfigured error={q.error}>Auditor grants need emserver --auditor-grants FILE.</NotConfigured>;
  }
  if (!q.data) return <p className="text-sm text-muted">Loading auditor grants…</p>;
  const active = q.data.grants.filter((g) => g.status === "active").length;
  return (
    <p className="text-sm">
      {plural(active, "active grant")} of {plural(q.data.grants.length, "grant")} in total.
    </p>
  );
}

function RouteSummary() {
  const q = useQuery(alertRoutesQuery());
  if (q.isError) {
    return <NotConfigured error={q.error}>Alert routes need emserver --alert-routes FILE.</NotConfigured>;
  }
  if (!q.data) return <p className="text-sm text-muted">Loading alert routes…</p>;
  return <p className="text-sm">{plural(q.data.routes.length, "alert route")}.</p>;
}

// --- Alert routes ------------------------------------------------------------------------------

type DestKind = "webhook" | "chat" | "email";
const SEVERITIES = ["", "info", "low", "medium", "high"] as const;

interface RouteForm {
  name: string;
  kind: DestKind;
  url: string;
  secretEnv: string;
  chatFormat: "slack" | "teams";
  urlEnv: string;
  to: string;
  providers: string;
  evidenceTypes: string;
  streams: string;
  kinds: string;
  states: string;
  minSeverity: (typeof SEVERITIES)[number];
}

const emptyRoute: RouteForm = {
  name: "",
  kind: "webhook",
  url: "",
  secretEnv: "",
  chatFormat: "slack",
  urlEnv: "",
  to: "",
  providers: "",
  evidenceTypes: "",
  streams: "",
  kinds: "",
  states: "",
  minSeverity: "",
};

function formOf(r: AlertRoute): RouteForm {
  const d = r.destination;
  const m = r.match;
  return {
    ...emptyRoute,
    name: r.name,
    kind: d.kind,
    secretEnv: d.secretEnv ?? "",
    chatFormat: d.chatFormat ?? "slack",
    urlEnv: d.urlEnv ?? "",
    to: (d.to ?? []).join(", "),
    providers: (m.providers ?? []).join(", "),
    evidenceTypes: (m.evidenceTypes ?? []).join(", "),
    streams: (m.streams ?? []).join(", "),
    kinds: (m.kinds ?? []).join(", "),
    states: (m.states ?? []).join(", "),
    minSeverity: m.minSeverity ?? "",
  };
}

function inputOf(f: RouteForm, editing: boolean): AlertRouteInput {
  const match: AlertRouteInput["match"] = {
    providers: splitList(f.providers),
    evidenceTypes: splitList(f.evidenceTypes),
    streams: splitList(f.streams),
    kinds: splitList(f.kinds),
    states: splitList(f.states),
    ...(f.minSeverity ? { minSeverity: f.minSeverity } : {}),
  };
  const base: AlertRouteInput = editing ? { match } : { name: f.name.trim(), match };
  switch (f.kind) {
    case "webhook":
      // The URL is write-only: left empty while editing, the server keeps the stored one.
      return {
        ...base,
        webhook: { ...(f.url.trim() ? { url: f.url.trim() } : {}), ...(f.secretEnv.trim() ? { secretEnv: f.secretEnv.trim() } : {}) },
      };
    case "chat":
      return { ...base, chat: { format: f.chatFormat, urlEnv: f.urlEnv.trim() } };
    case "email":
      return { ...base, email: { to: splitList(f.to) } };
  }
}

function destinationText(r: AlertRoute): ReactNode {
  const d = r.destination;
  switch (d.kind) {
    case "webhook":
      return (
        <>
          Signed webhook, URL ending <code className="font-mono">…{d.urlLast4}</code>{" "}
          <span className="text-muted">
            (fingerprint <code className="font-mono">{d.urlFingerprint}</code>; secret in{" "}
            <code className="font-mono">{d.secretEnv || "EVIDENCEMESH_ALERT_SECRET"}</code>)
          </span>
        </>
      );
    case "chat":
      return (
        <>
          {d.chatFormat === "teams" ? "Microsoft Teams" : "Slack"} chat, URL in{" "}
          <code className="font-mono">{d.urlEnv}</code>
        </>
      );
    case "email":
      return <>Email to {(d.to ?? []).join(", ")}</>;
  }
}

function filterText(r: AlertRoute): string {
  const m = r.match;
  const parts: string[] = [];
  const add = (label: string, l: string[] | undefined) => {
    if (l && l.length > 0) parts.push(`${label}: ${l.join(", ")}`);
  };
  add("providers", m.providers);
  add("evidence types", m.evidenceTypes);
  add("streams", m.streams);
  add("kinds", m.kinds);
  add("states", m.states);
  if (m.minSeverity) parts.push(`severity ${m.minSeverity} or higher`);
  return parts.length > 0 ? parts.join("; ") : "every alert";
}

function RouteEditor({
  initial,
  editing,
  onCancel,
  onSaved,
}: {
  initial: AlertRoute | null;
  editing: boolean;
  onCancel: () => void;
  onSaved: (name: string) => void;
}) {
  const client = useQueryClient();
  const [f, setF] = useState<RouteForm>(initial ? formOf(initial) : emptyRoute);
  const set = <K extends keyof RouteForm>(k: K, v: RouteForm[K]) => setF((prev) => ({ ...prev, [k]: v }));
  const save = useMutation({
    mutationFn: () =>
      editing && initial
        ? admin.updateAlertRoute(initial.name, inputOf(f, true), initial.etag ?? "")
        : admin.createAlertRoute(inputOf(f, false)),
    onSuccess: (res) => {
      void client.invalidateQueries({ queryKey: keys.alertRoutes });
      const name = res.data?.name ?? f.name;
      toast(editing ? `Saved the alert route “${name}”.` : `Created the alert route “${name}”.`);
      onSaved(name);
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  const title = editing ? `Edit the alert route “${initial?.name ?? ""}”` : "New alert route";
  const headingId = useId();
  const stale = save.error instanceof ApiError && save.error.problemName === "precondition-failed";
  return (
    <form onSubmit={submit} aria-labelledby={headingId} className="space-y-5" noValidate>
      <h2 id={headingId} className="text-base font-semibold">
        {title}
      </h2>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField label="Name" hint="Lower-case letters, digits and hyphens. Cannot be changed later.">
          {({ id, describedBy }) => (
            <input
              id={id}
              aria-describedby={describedBy}
              className={inputClass}
              value={f.name}
              onChange={(e) => set("name", e.target.value)}
              disabled={editing}
              required
              autoComplete="off"
            />
          )}
        </FormField>
      </div>
      <fieldset className="space-y-3">
        <legend className={labelClass}>Destination</legend>
        <div className="flex flex-wrap gap-4">
          {(["webhook", "chat", "email"] as const).map((k) => (
            <label key={k} className="flex min-h-7 items-center gap-2 text-sm">
              <input
                type="radio"
                name="dest-kind"
                value={k}
                checked={f.kind === k}
                onChange={() => set("kind", k)}
                className="h-4 w-4 accent-accent"
              />
              {k === "webhook" ? "Signed webhook" : k === "chat" ? "Slack or Teams chat" : "Email"}
            </label>
          ))}
        </div>
        {f.kind === "webhook" ? (
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField
              label="Webhook URL"
              hint={
                editing && initial?.destination.kind === "webhook"
                  ? `Write-only. Leave empty to keep the stored URL (ending …${initial.destination.urlLast4 ?? ""}).`
                  : "https only. Write-only: it is never shown again, only its last four characters."
              }
            >
              {({ id, describedBy }) => (
                <input
                  id={id}
                  type="url"
                  aria-describedby={describedBy}
                  className={inputClass}
                  value={f.url}
                  onChange={(e) => set("url", e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                />
              )}
            </FormField>
            <FormField
              label="Signing secret variable (optional)"
              hint="The server environment variable holding the HMAC secret, starting with EVIDENCEMESH_ALERT_. Default EVIDENCEMESH_ALERT_SECRET."
            >
              {({ id, describedBy }) => (
                <input
                  id={id}
                  aria-describedby={describedBy}
                  className={`${inputClass} font-mono`}
                  value={f.secretEnv}
                  onChange={(e) => set("secretEnv", e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                />
              )}
            </FormField>
          </div>
        ) : null}
        {f.kind === "chat" ? (
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label="Chat format">
              {({ id }) => (
                <select
                  id={id}
                  className={inputClass}
                  value={f.chatFormat}
                  onChange={(e) => set("chatFormat", e.target.value === "teams" ? "teams" : "slack")}
                >
                  <option value="slack">Slack</option>
                  <option value="teams">Microsoft Teams</option>
                </select>
              )}
            </FormField>
            <FormField
              label="Chat URL variable"
              hint="The server environment variable holding the chat webhook URL (a credential), starting with EVIDENCEMESH_ALERT_."
            >
              {({ id, describedBy }) => (
                <input
                  id={id}
                  aria-describedby={describedBy}
                  className={`${inputClass} font-mono`}
                  value={f.urlEnv}
                  onChange={(e) => set("urlEnv", e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                />
              )}
            </FormField>
          </div>
        ) : null}
        {f.kind === "email" ? (
          <FormField label="Recipients" hint="Plain addresses, separated by commas. At most 20.">
            {({ id, describedBy }) => (
              <input
                id={id}
                aria-describedby={describedBy}
                className={inputClass}
                value={f.to}
                onChange={(e) => set("to", e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
        ) : null}
      </fieldset>
      <fieldset className="space-y-3">
        <legend className={labelClass}>Which alerts (empty fields match everything)</legend>
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {(
            [
              ["providers", "Providers", "For example m365, gws, slack."],
              ["evidenceTypes", "Evidence types", "For example mail, chat."],
              ["streams", "Streams", "Patterns such as gws/*/*/*."],
              ["kinds", "Kinds", "drift, gap, seed-incomplete, watch-source."],
              ["states", "Drift states", "For example confirmed, flaky."],
            ] as const
          ).map(([k, label, hint]) => (
            <FormField key={k} label={label} hint={`${hint} Separate with commas.`}>
              {({ id, describedBy }) => (
                <input
                  id={id}
                  aria-describedby={describedBy}
                  className={inputClass}
                  value={f[k]}
                  onChange={(e) => set(k, e.target.value)}
                  autoComplete="off"
                />
              )}
            </FormField>
          ))}
          <FormField label="Minimum severity">
            {({ id }) => (
              <select
                id={id}
                className={inputClass}
                value={f.minSeverity}
                onChange={(e) => set("minSeverity", (SEVERITIES.find((s) => s === e.target.value) ?? "") as RouteForm["minSeverity"])}
              >
                {SEVERITIES.map((s) => (
                  <option key={s} value={s}>
                    {s === "" ? "Any severity" : s}
                  </option>
                ))}
              </select>
            )}
          </FormField>
        </div>
      </fieldset>
      {save.error ? (
        <div role="alert" className="space-y-2">
          {stale ? (
            <p className="text-sm font-medium">
              Someone changed this route after you opened it. Cancel, then edit it again to see the current version.
            </p>
          ) : null}
          <ProblemAlert error={save.error} title="The route was not saved." />
        </div>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <button type="submit" className={buttonClass} disabled={save.isPending}>
          {save.isPending ? "Saving…" : editing ? "Save changes" : "Create route"}
        </button>
        <button type="button" className={secondaryButtonClass} onClick={onCancel} disabled={save.isPending}>
          Cancel
        </button>
      </div>
    </form>
  );
}

function testOutcome(r: AlertTestResult): { tone: Tone; text: string } {
  if (r.outcome === "delivered") {
    return { tone: "pass", text: `Test alert delivered to “${r.route}”${r.httpStatus ? ` (HTTP ${r.httpStatus})` : ""}.` };
  }
  const why = [r.httpStatus ? `HTTP ${r.httpStatus}` : "", r.errorClass ?? "", r.error ?? ""].filter(Boolean).join(" · ");
  return { tone: "fail", text: `Test alert to “${r.route}” failed${why ? `: ${why}` : ""}.` };
}

function RoutesTable({
  routes,
  onEdit,
  onTest,
  onDelete,
}: {
  routes: AlertRoute[];
  onEdit: (r: AlertRoute) => void;
  onTest: (r: AlertRoute) => void;
  onDelete: (r: AlertRoute) => void;
}) {
  return (
    <TableRegion label="Alert routes">
      <table className="w-full border-collapse">
        <caption className="sr-only">Alert routes, by name</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Name
            </th>
            <th scope="col" className={th}>
              Which alerts
            </th>
            <th scope="col" className={th}>
              Destination
            </th>
            <th scope="col" className={th}>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {routes.map((r) => (
            <tr key={r.name}>
              <th scope="row" className={`${td} text-left font-mono font-medium`}>
                {r.name}
              </th>
              <td className={td}>{filterText(r)}</td>
              <td className={td}>{destinationText(r)}</td>
              <td className={`${td} whitespace-nowrap`}>
                <span className="flex flex-wrap gap-1.5">
                  <button type="button" className={smallButtonClass} onClick={() => onEdit(r)} aria-label={`Edit ${r.name}`}>
                    Edit
                  </button>
                  <button
                    type="button"
                    className={smallButtonClass}
                    onClick={() => onTest(r)}
                    aria-label={`Send a test alert to ${r.name}`}
                  >
                    Send test
                  </button>
                  <button
                    type="button"
                    className={`${smallButtonClass} text-fail-fg`}
                    onClick={() => onDelete(r)}
                    aria-label={`Delete ${r.name}`}
                  >
                    Delete
                  </button>
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

export function AlertRoutesPage() {
  const { perms, loaded } = usePermissions();
  const allowed = perms.includes("alerts:admin");
  const q = useQuery({ ...alertRoutesQuery(), enabled: allowed });
  const client = useQueryClient();
  const [editing, setEditing] = useState<AlertRoute | "new" | null>(null);
  const [testing, setTesting] = useState<AlertRoute | null>(null);
  const [deleting, setDeleting] = useState<AlertRoute | null>(null);
  const [lastTest, setLastTest] = useState<AlertTestResult | null>(null);
  const test = useMutation({
    mutationFn: (r: AlertRoute) => admin.testAlertRoute(r.name),
    onSuccess: (res) => {
      if (!res.data) return;
      setLastTest(res.data);
      setTesting(null);
      const o = testOutcome(res.data);
      toast(o.text, o.tone === "pass" ? "success" : "error");
    },
  });
  const del = useMutation({
    mutationFn: (r: AlertRoute) => admin.deleteAlertRoute(r.name, r.etag ?? ""),
    onSuccess: (_res, r) => {
      void client.invalidateQueries({ queryKey: keys.alertRoutes });
      setDeleting(null);
      toast(`Deleted the alert route “${r.name}”.`);
    },
  });
  const header = (
    <PageHeader
      title="Alert routes"
      summary="Which alerts go to which webhook, chat channel or email address."
      actions={
        allowed && editing === null ? (
          <button type="button" className={buttonClass} onClick={() => setEditing("new")}>
            New route
          </button>
        ) : null
      }
    >
      <p>
        Routes add destinations on top of the server&apos;s own alert settings. Webhook URLs are write-only: after
        saving, only their last four characters and a fingerprint are shown. Secrets and chat URLs stay in environment
        variables on the server. Every change is recorded in the audit log. A running <code>emctl schedule</code> reads
        the routes when it starts.
      </p>
    </PageHeader>
  );
  if (loaded && !allowed) {
    return (
      <>
        {header}
        <NoPermission perm="alerts:admin" what="alert routes" />
      </>
    );
  }
  return (
    <>
      {header}
      {lastTest ? (
        <div role="status" className="mb-4">
          <Badge tone={testOutcome(lastTest).tone}>{lastTest.outcome}</Badge>{" "}
          <span className="text-sm">{testOutcome(lastTest).text}</span>
        </div>
      ) : null}
      {editing !== null ? (
        <Section title={editing === "new" ? "New route" : "Edit route"} id="route-editor" plain>
          <div className="rounded-lg border border-border bg-bg p-5 shadow-card">
            <RouteEditor
              key={editing === "new" ? "new" : editing.name}
              initial={editing === "new" ? null : editing}
              editing={editing !== "new"}
              onCancel={() => setEditing(null)}
              onSaved={() => setEditing(null)}
            />
          </div>
        </Section>
      ) : null}
      <QueryView
        query={q}
        label="alert routes"
        renderError={(err) => (
          <NotConfigured error={err}>
            This server does not manage an alert routes file. The operator starts emserver with{" "}
            <code className="font-mono">--alert-routes FILE</code> (or <code className="font-mono">alertRoutes</code> in
            the organisations file).
          </NotConfigured>
        )}
      >
        {(list) =>
          list.routes.length === 0 ? (
            <Empty title="No alert routes yet.">Create one with New route.</Empty>
          ) : (
            <RoutesTable
              routes={list.routes}
              onEdit={(r) => setEditing(r)}
              onTest={(r) => {
                test.reset();
                setTesting(r);
              }}
              onDelete={(r) => {
                del.reset();
                setDeleting(r);
              }}
            />
          )
        }
      </QueryView>
      <ConfirmDialog
        open={testing !== null}
        title="Send a test alert?"
        confirmLabel="Send test alert"
        busy={test.isPending}
        error={test.error}
        onConfirm={() => testing && test.mutate(testing)}
        onClose={() => setTesting(null)}
      >
        <p>
          This sends one alert marked as a delivery test (kind <code>test</code>, severity info) to the destination of{" "}
          <strong>{testing?.name}</strong>, once. It carries no test result. It is recorded in the delivery history and
          the audit log.
        </p>
      </ConfirmDialog>
      <ConfirmDialog
        open={deleting !== null}
        title="Delete this alert route?"
        confirmLabel="Delete route"
        danger
        busy={del.isPending}
        error={del.error}
        onConfirm={() => deleting && del.mutate(deleting)}
        onClose={() => setDeleting(null)}
      >
        <p>
          The route <strong>{deleting?.name}</strong> stops receiving alerts. Its webhook URL is not kept anywhere, so to
          use it again you will need it in full.
        </p>
      </ConfirmDialog>
    </>
  );
}

// --- Auditor grants ----------------------------------------------------------------------------

const grantTone: Record<AuditorGrant["status"], Tone> = { active: "pass", expired: "neutral", revoked: "fail" };

function holderText(g: AuditorGrant): ReactNode {
  switch (g.holder) {
    case "subject":
      return (
        <>
          person, subject <code className="font-mono">{g.subject}</code>
        </>
      );
    case "email":
      return <>person, {g.email}</>;
    case "token":
      return (
        <>
          grant token <span className="text-muted">(hash starts </span>
          <code className="font-mono">{g.tokenFingerprint}</code>
          <span className="text-muted">)</span>
        </>
      );
  }
}

type HolderKind = "token" | "subject" | "email";

function GrantEditor({ onCancel, onCreated }: { onCancel: () => void; onCreated: (c: AuditorGrantCreated) => void }) {
  const client = useQueryClient();
  const [name, setName] = useState("");
  const [holder, setHolder] = useState<HolderKind>("token");
  const [who, setWho] = useState("");
  const [runs, setRuns] = useState("");
  const [auditLog, setAuditLog] = useState(false);
  const [days, setDays] = useState("30");
  const create = useMutation({
    mutationFn: () => {
      const input: AuditorGrantInput = {
        name: name.trim(),
        runs: splitList(runs),
        auditLog,
        expiresInDays: Number.parseInt(days, 10) || 0,
        ...(holder === "token" ? { token: true } : holder === "subject" ? { subject: who.trim() } : { email: who.trim() }),
      };
      return admin.createGrant(input);
    },
    onSuccess: (res) => {
      void client.invalidateQueries({ queryKey: keys.grants });
      if (res.data) onCreated(res.data);
    },
  });
  const headingId = useId();
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        create.mutate();
      }}
      aria-labelledby={headingId}
      className="space-y-5"
      noValidate
    >
      <h2 id={headingId} className="text-base font-semibold">
        New auditor grant
      </h2>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField label="Name" hint="Letters, digits, dot, underscore and hyphen; names are kept after revocation.">
          {({ id, describedBy }) => (
            <input
              id={id}
              aria-describedby={describedBy}
              className={inputClass}
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
              autoComplete="off"
            />
          )}
        </FormField>
        <FormField label="Expires after (days)" hint="1 to 365. The PRD default is 30.">
          {({ id, describedBy }) => (
            <input
              id={id}
              type="number"
              min={1}
              max={365}
              aria-describedby={describedBy}
              className={inputClass}
              value={days}
              onChange={(e) => setDays(e.target.value)}
            />
          )}
        </FormField>
      </div>
      <fieldset className="space-y-3">
        <legend className={labelClass}>Who holds it</legend>
        <div className="flex flex-wrap gap-4">
          {(
            [
              ["token", "A new grant token (shown once)"],
              ["subject", "A signed-in person, by subject"],
              ["email", "A signed-in person, by email"],
            ] as const
          ).map(([k, label]) => (
            <label key={k} className="flex min-h-7 items-center gap-2 text-sm">
              <input
                type="radio"
                name="holder"
                value={k}
                checked={holder === k}
                onChange={() => setHolder(k)}
                className="h-4 w-4 accent-accent"
              />
              {label}
            </label>
          ))}
        </div>
        {holder !== "token" ? (
          <FormField
            label={holder === "subject" ? "Subject (the ID token's sub)" : "Email address"}
            hint="The grant opens runs only while the roles file gives this person the role External Auditor."
          >
            {({ id, describedBy }) => (
              <input
                id={id}
                aria-describedby={describedBy}
                className={inputClass}
                type={holder === "email" ? "email" : "text"}
                value={who}
                onChange={(e) => setWho(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
        ) : null}
      </fieldset>
      <FormField label="Runs" hint="Run IDs (run_…), one per line or separated by commas. Every run must be in the ledger.">
        {({ id, describedBy }) => (
          <textarea
            id={id}
            aria-describedby={describedBy}
            className={`${inputClass} min-h-24 font-mono`}
            value={runs}
            onChange={(e) => setRuns(e.target.value)}
            spellCheck={false}
          />
        )}
      </FormField>
      <label className="flex items-start gap-2 text-sm">
        <input
          type="checkbox"
          checked={auditLog}
          onChange={(e) => setAuditLog(e.target.checked)}
          className="mt-0.5 h-4 w-4 accent-accent"
        />
        <span>
          Also let the auditor read this organisation&apos;s audit log (<code className="font-mono">audit:read</code>).
        </span>
      </label>
      {create.error ? (
        <div role="alert">
          <ProblemAlert error={create.error} title="The grant was not created." />
        </div>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <button type="submit" className={buttonClass} disabled={create.isPending}>
          {create.isPending ? "Creating…" : "Create grant"}
        </button>
        <button type="button" className={secondaryButtonClass} onClick={onCancel} disabled={create.isPending}>
          Cancel
        </button>
      </div>
    </form>
  );
}

function TokenDialog({ created, onClose }: { created: AuditorGrantCreated | null; onClose: () => void }) {
  const titleId = useId();
  const tokenId = useId();
  return (
    <Dialog open={created !== null} onClose={onClose} titleId={titleId} title="Grant token: shown once">
      <div className="space-y-4 p-5 text-sm">
        <p role="alert" className="font-medium">
          Copy this token now and give it to the auditor over a secure channel. The server keeps only its hash and
          cannot show it again.
        </p>
        <div className="flex flex-col gap-1">
          <label htmlFor={tokenId} className={labelClass}>
            Token for the grant “{created?.grant.name}”
          </label>
          <div className="flex items-center gap-2">
            <input
              id={tokenId}
              readOnly
              className={`${inputClass} w-full font-mono`}
              value={created?.token ?? ""}
              onFocus={(e) => e.currentTarget.select()}
            />
            {created?.token ? <CopyButton value={created.token} what="grant token" /> : null}
          </div>
        </div>
        <p className="text-muted">
          The auditor sends it as <code className="font-mono">Authorization: Bearer ema_…</code>. It opens only the
          runs this grant names, until it expires or is revoked.
        </p>
        <div className="flex justify-end">
          <button type="button" className={buttonClass} onClick={onClose}>
            I have copied the token
          </button>
        </div>
      </div>
    </Dialog>
  );
}

function GrantsTable({ grants, onRevoke }: { grants: AuditorGrant[]; onRevoke: (g: AuditorGrant) => void }) {
  return (
    <TableRegion label="Auditor grants">
      <table className="w-full border-collapse">
        <caption className="sr-only">Auditor grants, by name</caption>
        <thead>
          <tr>
            {["Name", "Status", "Holder", "Runs", "Audit log", "Created", "Expires"].map((h) => (
              <th key={h} scope="col" className={th}>
                {h}
              </th>
            ))}
            <th scope="col" className={th}>
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {grants.map((g) => (
            <tr key={g.name}>
              <th scope="row" className={`${td} text-left font-mono font-medium`}>
                {g.name}
              </th>
              <td className={td}>
                <Badge tone={grantTone[g.status]}>{g.status}</Badge>
              </td>
              <td className={td}>{holderText(g)}</td>
              <td className={td}>
                {g.runs.length === 0 ? (
                  <span className="text-muted">none</span>
                ) : (
                  <ul className="space-y-0.5">
                    {g.runs.map((r) => (
                      <li key={r}>
                        <Link to="/runs/$runId" params={{ runId: r }} className="font-mono text-xs">
                          {r}
                        </Link>
                      </li>
                    ))}
                  </ul>
                )}
              </td>
              <td className={td}>{g.auditLog ? "yes" : "no"}</td>
              <td className={td}>
                <Time iso={g.created} />
              </td>
              <td className={td}>
                <Time iso={g.expires} />
              </td>
              <td className={td}>
                {g.status === "revoked" ? (
                  <span className="text-muted">
                    revoked <Time iso={g.revoked} />
                  </span>
                ) : (
                  <button
                    type="button"
                    className={`${smallButtonClass} text-fail-fg`}
                    onClick={() => onRevoke(g)}
                    aria-label={`Revoke ${g.name}`}
                  >
                    Revoke
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

export function GrantsPage() {
  const { perms, loaded } = usePermissions();
  const allowed = perms.includes("auditors:grant");
  const q = useQuery({ ...grantsQuery(), enabled: allowed });
  const client = useQueryClient();
  const [creating, setCreating] = useState(false);
  const [created, setCreated] = useState<AuditorGrantCreated | null>(null);
  const [revoking, setRevoking] = useState<AuditorGrant | null>(null);
  const revoke = useMutation({
    mutationFn: (g: AuditorGrant) => admin.revokeGrant(g.name),
    onSuccess: (_res, g) => {
      void client.invalidateQueries({ queryKey: keys.grants });
      setRevoking(null);
      toast(`Revoked the grant “${g.name}”.`);
    },
  });
  const header = (
    <PageHeader
      title="Auditor grants"
      summary="Time-boxed read access for External Auditors to named runs."
      actions={
        allowed && !creating ? (
          <button type="button" className={buttonClass} onClick={() => setCreating(true)}>
            New grant
          </button>
        ) : null
      }
    >
      <p>
        A grant opens a run&apos;s detail, report, PDF and evidence pack for the runs it names, until it expires or is
        revoked; every view by the auditor is in the audit log. Expiry is checked on every request.
      </p>
    </PageHeader>
  );
  if (loaded && !allowed) {
    return (
      <>
        {header}
        <NoPermission perm="auditors:grant" what="auditor grants" />
      </>
    );
  }
  return (
    <>
      {header}
      {creating ? (
        <div className="mb-(--em-gap) rounded-lg border border-border bg-bg p-5 shadow-card">
          <GrantEditor
            onCancel={() => setCreating(false)}
            onCreated={(c) => {
              setCreating(false);
              toast(`Created the grant “${c.grant.name}”.`);
              if (c.token) setCreated(c);
            }}
          />
        </div>
      ) : null}
      <QueryView
        query={q}
        label="auditor grants"
        renderError={(err) => (
          <NotConfigured error={err}>
            This server has no auditor grants file. The operator starts emserver with{" "}
            <code className="font-mono">--auditor-grants FILE</code>.
          </NotConfigured>
        )}
      >
        {(list) =>
          list.grants.length === 0 ? (
            <Empty title="No auditor grants yet.">Create one with New grant.</Empty>
          ) : (
            <GrantsTable
              grants={list.grants}
              onRevoke={(g) => {
                revoke.reset();
                setRevoking(g);
              }}
            />
          )
        }
      </QueryView>
      <TokenDialog created={created} onClose={() => setCreated(null)} />
      <ConfirmDialog
        open={revoking !== null}
        title="Revoke this grant?"
        confirmLabel="Revoke grant"
        danger
        busy={revoke.isPending}
        error={revoke.error}
        onConfirm={() => revoking && revoke.mutate(revoking)}
        onClose={() => setRevoking(null)}
      >
        <p>
          <strong>{revoking?.name}</strong> stops working on the auditor&apos;s next request. A revoked grant cannot be
          restored; create a new one with another name instead.
        </p>
      </ConfirmDialog>
    </>
  );
}
