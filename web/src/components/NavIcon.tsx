import type { JSX } from "react";
import type { NavIconName } from "../lib/nav";
import {
  BellIcon,
  ChangesIcon,
  CompareIcon,
  DriftIcon,
  GapIcon,
  HelpIcon,
  KeyIcon,
  LockIcon,
  OverviewIcon,
  PackIcon,
  ReportIcon,
  RunsIcon,
  SettingsIcon,
  ShieldIcon,
  UserCheckIcon,
} from "./icons";

const icons: Record<NavIconName, (p: { className?: string }) => JSX.Element> = {
  overview: OverviewIcon,
  runs: RunsIcon,
  compare: CompareIcon,
  drift: DriftIcon,
  gaps: GapIcon,
  weekly: ReportIcon,
  packs: PackIcon,
  keys: KeyIcon,
  changes: ChangesIcon,
  alerts: BellIcon,
  help: HelpIcon,
  audit: LockIcon,
  admin: ShieldIcon,
  grants: UserCheckIcon,
  settings: SettingsIcon,
};

/** The icon of a navigation item (decorative: the label carries the meaning). */
export function NavIcon({ name, className }: { name: NavIconName; className?: string }) {
  const I = icons[name];
  return <I {...(className ? { className } : {})} />;
}
