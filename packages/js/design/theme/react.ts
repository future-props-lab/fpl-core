import { useEffect, useState } from "react";
import {
  loadTheme,
  systemTheme,
  THEME_KEY,
  type ThemeMode,
} from "./preference";
export {
  loadTheme,
  systemTheme,
  THEME_KEY,
  type ThemeMode,
} from "./preference";
export { ThemeToggle } from "./ThemeToggle";

const changed = "future-props:theme-change";
const valid = (value: unknown): value is ThemeMode =>
  value === "light" || value === "dark";
const temporaryPreference = "data-theme-local-preference";
function temporaryTheme() {
  if (typeof document === "undefined") return undefined;
  const value = document.documentElement.getAttribute(temporaryPreference);
  return valid(value) ? value : undefined;
}
function hasSavedPreference() {
  if (temporaryTheme()) return true;
  try {
    return valid(localStorage.getItem(THEME_KEY));
  } catch {
    return false;
  }
}
function commitTheme(theme: ThemeMode) {
  const root = document.documentElement;
  if (root.dataset.theme !== theme) {
    root.setAttribute("data-theme-changing", "");
    root.dataset.theme = theme;
    void root.offsetHeight;
    if (window.requestAnimationFrame)
      window.requestAnimationFrame(() =>
        window.requestAnimationFrame(() => {
          if (root.dataset.theme === theme)
            root.removeAttribute("data-theme-changing");
        }),
      );
    else root.removeAttribute("data-theme-changing");
  }
}

/** Apply in this document and notify every mounted theme control. */
export function applyTheme(theme: ThemeMode, persist = true): void {
  if (persist) {
    try {
      localStorage.setItem(THEME_KEY, theme);
      document.documentElement.removeAttribute(temporaryPreference);
    } catch {
      // Document-owned state also reaches later mounts and separately bundled consumers.
      document.documentElement.setAttribute(temporaryPreference, theme);
    }
  }
  commitTheme(theme);
  window.dispatchEvent(
    new CustomEvent(changed, { detail: { theme, preferred: persist } }),
  );
}

export function useTheme(): [ThemeMode, (theme: ThemeMode) => void] {
  const [theme, setTheme] = useState<ThemeMode>(
    () => temporaryTheme() ?? loadTheme(),
  );
  const [preferred, setPreferred] = useState(hasSavedPreference);
  useEffect(() => commitTheme(theme), [theme]);
  useEffect(() => {
    const syncLocal = (event: Event) => {
      const detail = (
        event as CustomEvent<{ theme?: unknown; preferred?: unknown }>
      ).detail;
      if (!valid(detail?.theme) || typeof detail.preferred !== "boolean")
        return;
      setTheme(detail.theme);
      setPreferred(detail.preferred);
    };
    const syncStorage = (event: StorageEvent) => {
      if (event.key !== THEME_KEY && event.key !== null) return;
      try {
        if (event.storageArea !== localStorage) return;
      } catch {
        return;
      }
      document.documentElement.removeAttribute(temporaryPreference);
      setTheme(valid(event.newValue) ? event.newValue : systemTheme());
      setPreferred(valid(event.newValue));
    };
    window.addEventListener(changed, syncLocal);
    window.addEventListener("storage", syncStorage);
    return () => {
      window.removeEventListener(changed, syncLocal);
      window.removeEventListener("storage", syncStorage);
    };
  }, []);
  useEffect(() => {
    if (preferred) return;
    const media = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!media) return;
    const syncSystem = (event: MediaQueryListEvent) =>
      setTheme(event.matches ? "dark" : "light");
    media.addEventListener?.("change", syncSystem);
    return () => media.removeEventListener?.("change", syncSystem);
  }, [preferred]);
  return [
    theme,
    (value) => {
      setTheme(value);
      setPreferred(true);
      applyTheme(value);
    },
  ];
}
