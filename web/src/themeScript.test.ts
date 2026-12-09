import { afterEach, describe, expect, it, vi } from "vitest";

import indexHtml from "../index.html?raw";
import { installMatchMedia } from "./test/matchMedia";

/** The inline script of index.html: the one script tag without attributes. */
function themeScript(): string {
  const script = /<script>([\s\S]*?)<\/script>/.exec(indexHtml)?.[1];
  if (!script) {
    throw new Error("index.html has no inline script.");
  }
  return script;
}

/** Runs the inline script as the browser would on a page with this query. */
function loadPage(search: string): void {
  window.history.replaceState(null, "", `/${search}`);
  // An indirect eval runs the text as a plain global script, like a script tag.
  window.eval(themeScript());
}

afterEach(() => {
  window.history.replaceState(null, "", "/");
});

describe("the inline theme script in index.html", () => {
  it.each([
    { search: "?theme=dark", stored: "light", osDark: false, theme: "dark" },
    { search: "?theme=light", stored: "dark", osDark: true, theme: "light" },
    { search: "?theme=dark", stored: null, osDark: false, theme: "dark" },
    { search: "?theme=blue", stored: "dark", osDark: false, theme: "dark" },
    { search: "?theme=blue", stored: null, osDark: true, theme: "dark" },
    { search: "", stored: "dark", osDark: false, theme: "dark" },
    { search: "", stored: "light", osDark: true, theme: "light" },
    { search: "", stored: "blue", osDark: true, theme: "dark" },
    { search: "", stored: "blue", osDark: false, theme: "light" },
    { search: "", stored: null, osDark: true, theme: "dark" },
    { search: "", stored: null, osDark: false, theme: "light" },
  ])(
    'query "$search", stored $stored, OS dark $osDark -> $theme',
    ({ search, stored, osDark, theme }) => {
      if (stored !== null) {
        window.localStorage.setItem("ops-theme", stored);
      }
      installMatchMedia(osDark);

      loadPage(search);

      expect(document.documentElement.dataset.theme).toBe(theme);
      // The script only reads the stored choice. It never writes one.
      expect(window.localStorage.getItem("ops-theme")).toBe(stored);
    },
  );

  it("falls back to the OS setting when the browser blocks storage", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("storage is blocked");
    });
    installMatchMedia(true);

    loadPage("");

    expect(document.documentElement.dataset.theme).toBe("dark");
  });

  it("falls back to light when the browser has no matchMedia", () => {
    vi.stubGlobal("matchMedia", undefined);

    loadPage("");

    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("turns motion off for ?motion=0 only", () => {
    loadPage("?motion=1");
    expect(document.documentElement.dataset.motion).toBeUndefined();

    loadPage("");
    expect(document.documentElement.dataset.motion).toBeUndefined();

    loadPage("?theme=dark&motion=0");
    expect(document.documentElement.dataset.motion).toBe("off");
    expect(document.documentElement.dataset.theme).toBe("dark");
  });

  it("stands before the stylesheets and the app, so the theme is set before first paint", () => {
    const inline = indexHtml.indexOf("<script>");

    expect(inline).toBeGreaterThan(-1);
    expect(inline).toBeLessThan(indexHtml.indexOf('rel="stylesheet"'));
    expect(inline).toBeLessThan(indexHtml.indexOf('<script type="module"'));
  });
});
