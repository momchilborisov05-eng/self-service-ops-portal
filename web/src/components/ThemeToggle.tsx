import { useState } from "react";

import { Icon } from "./Icon";

type Theme = "light" | "dark";

const STORAGE_KEY = "ops-theme";

/**
 * The theme on screen. The inline script in index.html sets data-theme before
 * the first paint, so that comes first; the OS setting is the fallback.
 */
function currentTheme(): Theme {
  const { theme } = document.documentElement.dataset;
  if (theme === "light" || theme === "dark") {
    return theme;
  }
  try {
    return window.matchMedia("(prefers-color-scheme: dark)").matches
      ? "dark"
      : "light";
  } catch {
    return "light";
  }
}

export function ThemeToggle() {
  const [theme, setTheme] = useState(currentTheme);
  const next: Theme = theme === "dark" ? "light" : "dark";
  const label = `Switch to ${next} theme`;

  function toggle() {
    document.documentElement.dataset.theme = next;
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // Storage is blocked: the choice then lasts until the page reloads.
    }
    setTheme(next);
  }

  return (
    <button
      type="button"
      className="btn btn-ghost btn-icon"
      aria-label={label}
      title={label}
      onClick={toggle}
    >
      <Icon name={next === "dark" ? "moon" : "sun"} />
    </button>
  );
}
