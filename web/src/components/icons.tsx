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
