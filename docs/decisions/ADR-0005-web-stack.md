# ADR-0005 — Web app: Vite + React + TypeScript SPA, TanStack Query/Router, Tailwind + Radix primitives

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15

## Context
The dashboard is an authenticated expert tool (no SEO, no public pages besides the drift feed which
the Go server renders). It must be fast, dense, keyboard-friendly, themeable (light/dark) and
accessible (WCAG 2.2 AA target).

## Options
- Next.js / Remix meta-framework: SSR not needed; adds a Node server to operate.
- **Vite SPA served as static files by `emserver`**: one deployable, no Node in production.

## Decision
Vite + React 18/19 + TypeScript (strict), TanStack Query (server state) and TanStack Router
(type-safe routes), Tailwind CSS with design tokens as CSS variables, Radix UI primitives
(shadcn/ui-style components copied into the repo, not a runtime dependency), Vitest + Testing
Library for unit tests, Playwright for E2E, axe-core for accessibility checks.
The API contract is an OpenAPI 3.1 document generated/maintained in `internal/api/openapi.yaml`;
TypeScript types are generated from it so UI and API cannot drift silently.

## Consequences
- Static assets embedded into the Go binary with `embed` → single artefact for SaaS and self-host.
