// Small inline SVG icons (no icon library). Always decorative: the text next to them carries the
// meaning, so they are aria-hidden.
import type { ReactNode } from "react";

function Svg({ children, className = "h-4 w-4" }: { children: ReactNode; className?: string }) {
  return (
    <svg
      aria-hidden="true"
      focusable="false"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.25"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={`shrink-0 ${className}`}
    >
      {children}
    </svg>
  );
}

type IconProps = { className?: string };

export const CheckIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="12" cy="12" r="9.5" />
    <path d="M7.5 12.5l3 3 6-6.5" />
  </Svg>
);
export const WarnIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M12 3.2L1.9 20.5h20.2L12 3.2z" />
    <path d="M12 10v4.5M12 17.6v.1" />
  </Svg>
);
export const FailIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="12" cy="12" r="9.5" />
    <path d="M8.5 8.5l7 7M15.5 8.5l-7 7" />
  </Svg>
);
export const QuestionIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="12" cy="12" r="9.5" strokeDasharray="3 2.4" />
    <path d="M9.6 9.4a2.5 2.5 0 014.8 1c0 1.7-2.4 2.1-2.4 3.6M12 17v.1" />
  </Svg>
);
export const InfoIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="12" cy="12" r="9.5" />
    <path d="M12 11v6M12 7.5v.1" />
  </Svg>
);
export const ShieldOffIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M12 2.8l8 3v6c0 4.6-3.3 8.3-8 9.6-4.7-1.3-8-5-8-9.6v-6l8-3z" />
    <path d="M9 9l6 6M15 9l-6 6" />
  </Svg>
);
export const ExternalIcon = ({ className = "h-3.5 w-3.5" }: IconProps) => (
  <Svg className={className}>
    <path d="M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 01-1 1H5a1 1 0 01-1-1V7a1 1 0 011-1h5" />
  </Svg>
);
export const FeedIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M5 5a14 14 0 0114 14M5 11a8 8 0 018 8" />
    <circle cx="6" cy="18" r="1.2" />
  </Svg>
);
export const GapIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="3.5" y="5" width="17" height="15" rx="1.5" />
    <path d="M3.5 10h17M8 3v4M16 3v4M9.5 13.5l5 4M14.5 13.5l-5 4" />
  </Svg>
);
export const LockIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="5" y="10.5" width="14" height="10" rx="1.5" />
    <path d="M8 10.5V7.5a4 4 0 018 0v3" />
  </Svg>
);
export const CopyIcon = ({ className = "h-3.5 w-3.5" }: IconProps) => (
  <Svg className={className}>
    <rect x="8.5" y="8.5" width="11.5" height="11.5" rx="1.5" />
    <path d="M15.5 8.5V5.5a1.5 1.5 0 00-1.5-1.5H5.5A1.5 1.5 0 004 5.5V14a1.5 1.5 0 001.5 1.5h3" />
  </Svg>
);

// ---- Navigation and toolbar icons ----------------------------------------------------------------
export const OverviewIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="3.5" y="3.5" width="7" height="7" rx="1.2" />
    <rect x="13.5" y="3.5" width="7" height="7" rx="1.2" />
    <rect x="3.5" y="13.5" width="7" height="7" rx="1.2" />
    <rect x="13.5" y="13.5" width="7" height="7" rx="1.2" />
  </Svg>
);
export const RunsIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M8 6h12M8 12h12M8 18h12" />
    <circle cx="4" cy="6" r="1" />
    <circle cx="4" cy="12" r="1" />
    <circle cx="4" cy="18" r="1" />
  </Svg>
);
export const CompareIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="3.5" y="4" width="7" height="16" rx="1.2" />
    <rect x="13.5" y="4" width="7" height="16" rx="1.2" />
    <path d="M6 9h2M16 9h2M6 13h2M16 13h2" />
  </Svg>
);
export const DriftIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M3 12h4l2.5-6 5 12 2.5-6h4" />
  </Svg>
);
export const ReportIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M6 3h8l4 4v14H6z" />
    <path d="M14 3v4h4M9 12h6M9 16h6" />
  </Svg>
);
export const PackIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M3.5 7.5L12 3l8.5 4.5v9L12 21l-8.5-4.5z" />
    <path d="M3.5 7.5L12 12l8.5-4.5M12 12v9" />
  </Svg>
);
export const KeyIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="8" cy="12" r="4" />
    <path d="M12 12h9M18 12v3M21 12v2" />
  </Svg>
);
export const ChangesIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M4 10v4h3l6 4V6L7 10z" />
    <path d="M16.5 9a4 4 0 010 6M19 6.5a7.5 7.5 0 010 11" />
  </Svg>
);
export const BellIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M6 16V11a6 6 0 0112 0v5l1.5 2h-15z" />
    <path d="M10 20.5a2 2 0 004 0" />
  </Svg>
);
export const HelpIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="12" cy="12" r="9.5" />
    <path d="M9.6 9.4a2.5 2.5 0 014.8 1c0 1.7-2.4 2.1-2.4 3.6M12 17v.1" />
  </Svg>
);
export const SettingsIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M4 7h10M18 7h2M4 17h4M12 17h8" />
    <circle cx="16" cy="7" r="2" />
    <circle cx="10" cy="17" r="2" />
  </Svg>
);
export const SearchIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="11" cy="11" r="6.5" />
    <path d="M16 16l4.5 4.5" />
  </Svg>
);
export const MenuIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M4 6.5h16M4 12h16M4 17.5h16" />
  </Svg>
);
export const CloseIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M6 6l12 12M18 6L6 18" />
  </Svg>
);
export const CollapseIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="3.5" y="4" width="17" height="16" rx="1.5" />
    <path d="M9 4v16M15.5 10l-2 2 2 2" />
  </Svg>
);
export const ExpandIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="3.5" y="4" width="17" height="16" rx="1.5" />
    <path d="M9 4v16M13.5 10l2 2-2 2" />
  </Svg>
);
export const RefreshIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M20 11a8 8 0 00-14.3-4.9L4 8M4 4v4h4M4 13a8 8 0 0014.3 4.9L20 16M20 20v-4h-4" />
  </Svg>
);
export const KeyboardIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <rect x="2.5" y="6" width="19" height="12" rx="1.5" />
    <path d="M6 10h.01M9.5 10h.01M13 10h.01M16.5 10h.01M7 14h10" />
  </Svg>
);
export const DownloadIcon = ({ className = "h-4 w-4" }: IconProps) => (
  <Svg className={className}>
    <path d="M12 4v11M7 10.5l5 5 5-5M5 20h14" />
  </Svg>
);
export const ColumnsIcon = ({ className = "h-4 w-4" }: IconProps) => (
  <Svg className={className}>
    <rect x="3.5" y="4" width="17" height="16" rx="1.5" />
    <path d="M9.5 4v16M14.5 4v16" />
  </Svg>
);
export const BookmarkIcon = ({ className = "h-4 w-4" }: IconProps) => (
  <Svg className={className}>
    <path d="M6.5 3.5h11v17l-5.5-4-5.5 4z" />
  </Svg>
);
export const FilterIcon = ({ className = "h-4 w-4" }: IconProps) => (
  <Svg className={className}>
    <path d="M4 5h16l-6 7.5V19l-4 1.5v-8z" />
  </Svg>
);
export const ChevronRightIcon = ({ className = "h-3.5 w-3.5" }: IconProps) => (
  <Svg className={className}>
    <path d="M9.5 6l6 6-6 6" />
  </Svg>
);
/** Sort state of a column: both arrows (unsorted), up (ascending) or down (descending). */
export const SortIcon = ({ dir, className = "h-3.5 w-3.5" }: IconProps & { dir: "asc" | "desc" | null }) => (
  <Svg className={className}>
    {dir === "asc" ? <path d="M12 19V5M6.5 10.5L12 5l5.5 5.5" /> : null}
    {dir === "desc" ? <path d="M12 5v14M6.5 13.5L12 19l5.5-5.5" /> : null}
    {dir === null ? <path d="M8 9.5l4-4.5 4 4.5M8 14.5l4 4.5 4-4.5" /> : null}
  </Svg>
);
export const SunIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="12" cy="12" r="4" />
    <path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M5.3 18.7l1.4-1.4M17.3 6.7l1.4-1.4" />
  </Svg>
);
/** The product mark (the same drawing as public/favicon.svg). */
export const LogoMark = ({ className = "h-7 w-7" }: IconProps) => (
  <svg aria-hidden="true" focusable="false" viewBox="0 0 32 32" className={`shrink-0 ${className}`}>
    <rect width="32" height="32" rx="7" fill="#1d4ed8" />
    <path
      d="M9 16.5l4.5 4.5L23 11"
      fill="none"
      stroke="#ffffff"
      strokeWidth="3"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

export const ShieldIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <path d="M12 3l7.5 3v5.5c0 4.5-3.2 8-7.5 9.5-4.3-1.5-7.5-5-7.5-9.5V6z" />
    <path d="M9 12l2 2 4-4" />
  </Svg>
);

export const UserCheckIcon = ({ className }: IconProps) => (
  <Svg {...(className ? { className } : {})}>
    <circle cx="9.5" cy="8" r="3.5" />
    <path d="M3 20c0-3.6 2.9-6 6.5-6s6.5 2.4 6.5 6" />
    <path d="M16 11l2 2 3.5-3.5" />
  </Svg>
);
