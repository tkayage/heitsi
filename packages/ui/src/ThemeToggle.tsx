"use client";

import { useCallback, useEffect, useState } from "react";
import { Ico } from "./Ico";

export type Theme = "light" | "dark";

const THEME_COOKIE = "hs-theme";

/**
 * Find the nearest `.hs[data-theme]` root for the current document and flip its attribute,
 * so the toggle works whether the theme element is the shell root or a higher `.hs` wrapper.
 */
function applyTheme(theme: Theme) {
  if (typeof document === "undefined") return;
  const roots = document.querySelectorAll<HTMLElement>(".hs[data-theme]");
  roots.forEach((el) => {
    el.setAttribute("data-theme", theme);
  });
  // Persist a server-readable cookie so the next SSR paint renders the right theme (no flash).
  document.cookie = `${THEME_COOKIE}=${theme};path=/;max-age=${60 * 60 * 24 * 365};samesite=lax`;
}

export interface ThemeToggleProps {
  /** Server-resolved initial theme (read from the cookie in the layout) — avoids first-paint flash. */
  initialTheme?: Theme;
  className?: string;
}

/**
 * ThemeToggle — flips `[data-theme]` on the `.hs` root and persists it via the `hs-theme`
 * cookie (Q4 resolution: cookie is SSR-readable, no light-flash). Renders the `.iconbtn`
 * primitive. Prop-driven (no admin assumptions), portable to the customer portal.
 */
export function ThemeToggle({ initialTheme = "light", className }: ThemeToggleProps) {
  const [theme, setTheme] = useState<Theme>(initialTheme);

  // Keep state in sync with whatever the SSR markup rendered on first mount.
  useEffect(() => {
    const root = document.querySelector<HTMLElement>(".hs[data-theme]");
    const current = root?.getAttribute("data-theme");
    if (current === "dark" || current === "light") {
      setTheme(current);
    }
  }, []);

  const toggle = useCallback(() => {
    setTheme((prev) => {
      const next: Theme = prev === "dark" ? "light" : "dark";
      applyTheme(next);
      return next;
    });
  }, []);

  return (
    <button
      type="button"
      className={["iconbtn", "bare", className ?? ""].filter(Boolean).join(" ")}
      onClick={toggle}
      aria-label={theme === "dark" ? "Switch to light theme" : "Switch to dark theme"}
      title={theme === "dark" ? "Light theme" : "Dark theme"}
    >
      <Ico name={theme === "dark" ? "sun" : "moon"} size={17} />
    </button>
  );
}
