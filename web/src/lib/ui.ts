// Open/closed state of the app-wide overlays: the command palette, the keyboard shortcuts help
// and the navigation drawer (small screens). Opened from buttons and from keyboard shortcuts.
import { createStore } from "./store";

export interface UiState {
  palette: boolean;
  shortcuts: boolean;
  drawer: boolean;
}

export const ui = createStore<UiState>({ palette: false, shortcuts: false, drawer: false });

export const openPalette = () => ui.set((s) => ({ ...s, palette: true, shortcuts: false }));
export const closePalette = () => ui.set((s) => ({ ...s, palette: false }));
export const openShortcuts = () => ui.set((s) => ({ ...s, shortcuts: true, palette: false }));
export const closeShortcuts = () => ui.set((s) => ({ ...s, shortcuts: false }));
export const setDrawer = (drawer: boolean) => ui.set((s) => ({ ...s, drawer }));
export const resetUiForTests = () => ui.set({ palette: false, shortcuts: false, drawer: false });
