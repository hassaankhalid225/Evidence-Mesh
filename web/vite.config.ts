/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// emserver (`emserver --store DIR`) listens here by default; the dev and preview servers proxy
// /api to it so the app always uses same-origin relative URLs, exactly as in production.
const apiTarget = process.env["EM_API_TARGET"] ?? "http://127.0.0.1:8080";

// The Content-Security-Policy the SPA is designed for (see README.md). The preview server sends
// it so `vite preview` exercises the production bundle under the same policy emserver will use.
export const spaCSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self'",
  "img-src 'self'",
  "font-src 'self'",
  "connect-src 'self'",
  "object-src 'none'",
  "base-uri 'none'",
  "form-action 'none'",
  "frame-ancestors 'none'",
].join("; ");

// /auth: emserver's login, callback and logout endpoints (when authentication is enabled).
const proxy = {
  "/api": {
    target: apiTarget,
    // emserver checks the Host header against its loopback allow-list.
    changeOrigin: true,
  },
  "/auth": {
    target: apiTarget,
    changeOrigin: true,
  },
};

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    // Into the Go tree, where internal/webui embeds it (go build -tags webui). Not committed.
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
    sourcemap: false,
    // No inline polyfill script; every supported browser has native modulepreload.
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
  },
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy,
  },
  preview: {
    host: "127.0.0.1",
    port: 4173,
    strictPort: true,
    proxy,
    headers: {
      "Content-Security-Policy": spaCSP,
      "X-Content-Type-Options": "nosniff",
      "Referrer-Policy": "no-referrer",
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    restoreMocks: true,
  },
});
