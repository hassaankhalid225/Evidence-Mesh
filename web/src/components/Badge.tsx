// Status badges. Colour is never the only signal (WCAG 1.4.1): every badge has a text label and
// an icon whose shape differs per state.
import type { ReactNode } from "react";
import type { DriftStatus, Verdict } from "../api/client";
import { CheckIcon, FailIcon, InfoIcon, QuestionIcon, WarnIcon } from "./icons";

export type Tone = "pass" | "warn" | "fail" | "info" | "neutral";

const toneClass: Record<Tone, string> = {
  pass: "bg-pass-bg text-pass-fg border-pass-border",
  warn: "bg-warn-bg text-warn-fg border-warn-border",
  fail: "bg-fail-bg text-fail-fg border-fail-border",
  info: "bg-info-bg text-info-fg border-info-border",
  neutral: "bg-neutral-bg text-neutral-fg border-neutral-border",
};

const toneIcon: Record<Tone, ReactNode> = {
  pass: <CheckIcon />,
  warn: <WarnIcon />,
  fail: <FailIcon />,
  info: <InfoIcon />,
  neutral: <QuestionIcon />,
};

export function Badge({ tone, children, icon }: { tone: Tone; children: ReactNode; icon?: ReactNode }) {
  return (
    <span
      className={`inline-flex items-center gap-1 whitespace-nowrap rounded border px-1.5 py-0.5 text-xs font-semibold ${toneClass[tone]}`}
    >
      {icon ?? toneIcon[tone]}
      {children}
    </span>
  );
}

export const verdictTone: Record<Verdict, Tone> = {
  PASS: "pass",
  WARN: "warn",
  FAIL: "fail",
  INCONCLUSIVE: "neutral",
  // The seeded ground truth was not proven intact: no PASS/FAIL was given.
  SEED_INCOMPLETE: "neutral",
};

export function VerdictBadge({ verdict }: { verdict: Verdict }) {
  return <Badge tone={verdictTone[verdict] ?? "neutral"}>{verdict}</Badge>;
}

export const driftTone: Record<DriftStatus, Tone> = {
  suspected: "warn",
  confirmed: "fail",
  flaky: "info",
  resolved: "pass",
};

export function DriftStatusBadge({ status }: { status: DriftStatus }) {
  const icon = status === "flaky" ? <QuestionIcon /> : undefined;
  return (
    <Badge tone={driftTone[status] ?? "neutral"} {...(icon ? { icon } : {})}>
      {status}
    </Badge>
  );
}
