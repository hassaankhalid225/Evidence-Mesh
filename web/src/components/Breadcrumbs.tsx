// Where the current page sits: "Runs › run_…", "Drift › Drift issue". Built from the location and
// the navigation list; the last crumb is the current page (aria-current="page").
import { Link, useRouterState } from "@tanstack/react-router";
import { ChevronRightIcon } from "./icons";
import { NAV_ITEMS, type NavPath } from "../lib/nav";

interface Crumb {
  label: string;
  to?: NavPath;
  mono?: boolean;
}

export function crumbsFor(pathname: string): Crumb[] {
  const label = (to: NavPath) => NAV_ITEMS.find((n) => n.to === to)?.label ?? to;
  const page = NAV_ITEMS.find((n) => n.to === pathname);
  if (pathname === "/") return [{ label: label("/") }];
  // The Administration area's own pages sit under it.
  if (page && pathname.startsWith("/admin/")) return [{ label: label("/admin"), to: "/admin" }, { label: page.label }];
  if (page) return [{ label: page.label }];
  if (pathname === "/drift/issue") return [{ label: label("/drift"), to: "/drift" }, { label: "Drift issue" }];
  const run = /^\/runs\/([^/]+)$/.exec(pathname);
  if (run?.[1])
    return [
      { label: label("/runs"), to: "/runs" },
      { label: decodeURIComponent(run[1]), mono: true },
    ];
  const delivery = /^\/alerts\/([^/]+)$/.exec(pathname);
  if (delivery?.[1])
    return [
      { label: label("/alerts"), to: "/alerts" },
      { label: decodeURIComponent(delivery[1]), mono: true },
    ];
  return [{ label: "Page not found" }];
}

export function Breadcrumbs() {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const crumbs = crumbsFor(pathname);
  return (
    <nav aria-label="Breadcrumb" className="min-w-0">
      <ol className="flex min-w-0 items-center gap-1.5 text-sm">
        {crumbs.map((c, i) => {
          const last = i === crumbs.length - 1;
          return (
            <li key={`${c.label}-${i}`} className={`flex min-w-0 items-center gap-1.5 ${last ? "" : "hidden sm:flex"}`}>
              {i > 0 ? <ChevronRightIcon className="hidden h-3.5 w-3.5 text-muted sm:block" /> : null}
              {c.to && !last ? (
                <Link to={c.to} className="text-muted no-underline hover:text-fg hover:underline">
                  {c.label}
                </Link>
              ) : (
                <span
                  aria-current={last ? "page" : undefined}
                  className={`truncate font-medium text-fg ${c.mono ? "font-mono text-[0.8125rem]" : ""}`}
                  title={c.label}
                >
                  {c.label}
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}
