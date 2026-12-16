// Short confirmations ("Copied", "Exported 22 rows"): shown for a few seconds in a polite live
// region. A toast never carries the only copy of information and has no controls.
import { createStore } from "./store";

export interface Toast {
  id: number;
  message: string;
  tone: "success" | "error" | "info";
}

export const toasts = createStore<Toast[]>([]);
let nextId = 1;
export const TOAST_MS = 4000;

export function toast(message: string, tone: Toast["tone"] = "success"): void {
  const id = nextId++;
  // At most three at a time: the oldest goes first.
  toasts.set((all) => [...all.slice(-2), { id, message, tone }]);
  setTimeout(() => toasts.set((all) => all.filter((t) => t.id !== id)), TOAST_MS);
}

export function clearToastsForTests(): void {
  toasts.set([]);
}
