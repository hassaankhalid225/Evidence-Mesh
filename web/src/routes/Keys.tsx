// Publisher key history (PRD F-EVD-10, ADR-0007): GET /api/v1/keys/history. Shows exactly what the
// server returned: the keys, every signed add / retire / revoke event with its RFC 3161 time, and
// the server's check of the history (the verifier's own code, run on this request). The raw file
// is a plain download link for offline checking with emverify; the page decides nothing itself.
import { useQuery } from "@tanstack/react-query";
import { KEY_HISTORY_FILE_URL, type KeyHistory } from "../api/client";
import { keyHistoryQuery } from "../api/queries";
import { Badge } from "../components/Badge";
import { CopyButton } from "../components/CopyButton";
import { Hash } from "../components/Hash";
import { DownloadIcon } from "../components/icons";
import {
  Empty,
  Field,
  Fields,
  PageHeader,
  Section,
  secondaryButtonClass,
  TableRegion,
  td,
  th,
  thNum,
  tdNum,
} from "../components/Page";
import { QueryView } from "../components/QueryView";
import { Time } from "../components/Time";

const stateBadge: Record<KeyHistory["state"], { tone: "pass" | "warn" | "fail" | "neutral"; text: string }> = {
  verified: { tone: "pass", text: "Verified by the server" },
  "integrity-only": { tone: "warn", text: "Integrity only" },
  unverified: { tone: "fail", text: "Does not verify" },
  "not-configured": { tone: "neutral", text: "No key history" },
};

const sourceText: Record<KeyHistory["source"], string> = {
  operator: "supplied to the server by its operator (emserver --key-history)",
  store: "the run store's keys/history.jsonl",
  none: "none",
};

const trustText: Record<KeyHistory["trust"]["publisherKey"], string> = {
  operator: "supplied to the server by its operator (independent of the store)",
  store: "the store's keys/ directory (same trust domain as the history)",
  pack: "none",
};

const statusTone: Record<KeyHistory["keys"][number]["status"], "pass" | "neutral" | "fail"> = {
  active: "pass",
  retired: "neutral",
  revoked: "fail",
};

/** Where a trust input came from, with the same badge tones as the run page's trust list. */
function TrustBadge({ src }: { src: KeyHistory["trust"]["publisherKey"] }) {
  return (
    <>
      <Badge tone={src === "operator" ? "pass" : "warn"}>{src === "pack" ? "none" : src}</Badge>{" "}
      <span className="text-muted">{trustText[src]}</span>
    </>
  );
}

const VERIFY_CMD =
  "emverify --key root.pub.pem --tsa-root tsa-root.pem --key-history history.jsonl <pack directory or ZIP>";

function KeysTable({ h }: { h: KeyHistory }) {
  return (
    <TableRegion label="Publisher keys">
      <table className="w-full border-collapse">
        <caption className="sr-only">Every key the history added, in the order they were added</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Key ID
            </th>
            <th scope="col" className={th}>
              Status (as of the last event)
            </th>
            <th scope="col" className={th}>
              Added (TSA time)
            </th>
            <th scope="col" className={th}>
              Retired
            </th>
            <th scope="col" className={th}>
              Compromised since
            </th>
            <th scope="col" className={th}>
              Public key (Ed25519, base64)
            </th>
          </tr>
        </thead>
        <tbody>
          {h.keys.map((k) => (
            <tr key={k.keyId}>
              <th scope="row" className={`${td} text-left font-normal`}>
                <Hash value={k.keyId} what={`key ID ${k.keyId.slice(0, 12)}`} />
                {k.root ? <div className="text-xs text-muted">root key (first in the history)</div> : null}
              </th>
              <td className={td}>
                <Badge tone={statusTone[k.status]}>{k.status}</Badge>
              </td>
              <td className={`${td} text-xs`}>
                <Time iso={k.addedAt} />
                <div className="text-muted">
                  by <code className="font-mono break-all">{k.addedBy === k.keyId ? "itself" : k.addedBy}</code>
                </div>
              </td>
              <td className={`${td} text-xs`}>{k.retiredAt ? <Time iso={k.retiredAt} /> : <span className="text-muted">no</span>}</td>
              <td className={`${td} text-xs`}>
                {k.compromisedSince ? <Time iso={k.compromisedSince} /> : <span className="text-muted">no</span>}
              </td>
              <td className={`${td} font-mono text-xs break-all`}>{k.publicKey}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function EventsTable({ h }: { h: KeyHistory }) {
  return (
    <TableRegion label="Key events">
      <table className="w-full border-collapse">
        <caption className="sr-only">Every signed event of the key history, in chain order</caption>
        <thead>
          <tr>
            <th scope="col" className={thNum}>
              #
            </th>
            <th scope="col" className={th}>
              Event
            </th>
            <th scope="col" className={th}>
              Key
            </th>
            <th scope="col" className={th}>
              Signed by
            </th>
            <th scope="col" className={th}>
              Time (RFC 3161)
            </th>
            <th scope="col" className={th}>
              Reason
            </th>
            <th scope="col" className={th}>
              Counted
            </th>
            <th scope="col" className={th}>
              Payload SHA-256
            </th>
          </tr>
        </thead>
        <tbody>
          {h.log.map((e) => (
            <tr key={e.seq}>
              <td className={tdNum}>{e.seq}</td>
              <th scope="row" className={`${td} text-left font-normal`}>
                {e.type}
                {e.compromisedSince ? (
                  <div className="text-xs text-muted">
                    compromised since <Time iso={e.compromisedSince} />
                  </div>
                ) : null}
              </th>
              <td className={`${td} font-mono text-xs break-all`}>{e.keyId}</td>
              <td className={`${td} font-mono text-xs break-all`}>{e.signer}</td>
              <td className={`${td} text-xs`}>
                <Time iso={e.at} />
              </td>
              <td className={`${td} text-xs`}>{e.reason || <span className="text-muted">none</span>}</td>
              <td className={td}>
                {e.counted ? (
                  "yes"
                ) : (
                  <Badge tone="warn">no: signer not valid then</Badge>
                )}
              </td>
              <td className={td}>
                <Hash value={e.payloadSha256} what={`event ${e.seq} payload SHA-256`} copy={false} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function KeysBody({ h }: { h: KeyHistory }) {
  const badge = stateBadge[h.state];
  return (
    <>
      <Section title="Server check" id="keys-check-heading">
        <div className="space-y-3">
          <p className="flex flex-wrap items-center gap-2 text-sm">
            <Badge tone={badge.tone}>{badge.text}</Badge>
            <span>{h.detail}</span>
          </p>
          <Fields>
            <Field label="History">{sourceText[h.source]}</Field>
            <Field label="Root key checked against">
              <TrustBadge src={h.trust.publisherKey} />
            </Field>
            <Field label="TSA root">
              <TrustBadge src={h.trust.tsaRoot} />
            </Field>
            {h.sha256 ? (
              <Field label="File SHA-256">
                <Hash value={h.sha256} what="key history SHA-256" />
              </Field>
            ) : null}
            {h.events > 0 ? (
              <>
                <Field label="Events">{h.events}</Field>
                <Field label="Head (last payload SHA-256)">
                  <Hash value={h.head} what="key history head" />
                </Field>
              </>
            ) : null}
          </Fields>
          {h.state !== "not-configured" && (h.trust.publisherKey !== "operator" || h.trust.tsaRoot !== "operator") ? (
            <p className="max-w-3xl text-sm text-muted">
              Only operator-supplied trust is independent of the store: someone who can write the store can replace its
              keys and its history together. For an independent check, download the history and run{" "}
              <code className="font-mono">emverify</code> with a root key and TSA root you obtained yourself.
            </p>
          ) : null}
        </div>
      </Section>
      {h.state === "not-configured" || h.state === "unverified" ? (
        <Empty>
          {h.state === "unverified"
            ? "No key or event is shown: the history does not verify."
            : "This server has no publisher key history. Each pack is checked against the copy of the history it ships."}
        </Empty>
      ) : (
        <>
          <Section
            title="Keys"
            id="keys-heading"
            description="Each key may sign from its add event until it is retired; a revoked key is invalid for anything time-stamped at or after its compromise time, and nothing before it."
          >
            <KeysTable h={h} />
          </Section>
          <Section title="Signed events" id="events-heading" description="Each event is signed by a key valid at its RFC 3161 time and names the SHA-256 of the previous event's payload.">
            <EventsTable h={h} />
          </Section>
          <Section title="Check it yourself" id="offline-heading">
            <div className="space-y-3 text-sm">
              <p>
                <a href={KEY_HISTORY_FILE_URL} download="history.jsonl" className={secondaryButtonClass}>
                  <DownloadIcon />
                  Download the signed key history (history.jsonl)
                </a>
              </p>
              <p className="max-w-3xl">
                Obtain the publisher&apos;s root key and TSA root independently of this server, then give the history
                to the offline verifier with a pack it signed (check V17):
              </p>
              <p className="flex items-start gap-2">
                <code className="block rounded-md bg-surface px-3 py-2 font-mono text-xs break-all">{VERIFY_CMD}</code>
                <CopyButton value={VERIFY_CMD} what="verify command" />
              </p>
            </div>
          </Section>
        </>
      )}
    </>
  );
}

export function KeysPage() {
  const q = useQuery(keyHistoryQuery());
  return (
    <>
      <PageHeader title="Signing keys" summary="The publisher's signed key history, as this server checks it.">
        Which keys may sign evidence packs and when, from the signed and time-stamped key history the server verifies
        packs with. The server checks the history on every visit with the same code as the offline verifier.
      </PageHeader>
      <QueryView query={q} label="the key history">
        {(h) => <KeysBody h={h} />}
      </QueryView>
    </>
  );
}
