import { describe, expect, it } from "vitest";

import tokensCss from "./tokens.css?raw";

// Every colour below is read from tokens.css itself, so a change to a token
// that breaks WCAG AA contrast fails here.

type Declarations = Map<string, string>;
type Rgb = [red: number, green: number, blue: number];

const WHITE: Rgb = [255, 255, 255];

/** The innermost rule blocks of the file, by selector. */
function parseBlocks(css: string): Map<string, Declarations> {
  const blocks = new Map<string, Declarations>();
  const withoutComments = css.replace(/\/\*[\s\S]*?\*\//g, "");
  for (const match of withoutComments.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selector = (match[1] ?? "").trim();
    const declarations: Declarations = new Map();
    for (const declaration of (match[2] ?? "").split(";")) {
      const colon = declaration.indexOf(":");
      if (colon > 0) {
        declarations.set(
          declaration.slice(0, colon).trim(),
          declaration.slice(colon + 1).trim(),
        );
      }
    }
    blocks.set(selector, declarations);
  }
  return blocks;
}

const blocks = parseBlocks(tokensCss);

function block(selector: string): Declarations {
  const declarations = blocks.get(selector);
  if (!declarations) {
    throw new Error(`tokens.css has no block for ${selector}`);
  }
  return declarations;
}

const light = block(":root");
const darkByMedia = block(':root:not([data-theme="light"])');
const darkByAttribute = block(':root[data-theme="dark"]');

const themes = [
  { theme: "light", tokens: light },
  { theme: "dark", tokens: new Map([...light, ...darkByAttribute]) },
];

/** Reads #rrggbb, var(--token) and color-mix(in srgb, A p%, B). */
function resolveColor(value: string, tokens: Declarations): Rgb {
  const hex = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(value);
  if (hex) {
    return [
      parseInt(hex[1] ?? "", 16),
      parseInt(hex[2] ?? "", 16),
      parseInt(hex[3] ?? "", 16),
    ];
  }
  const reference = /^var\((--[\w-]+)\)$/.exec(value);
  if (reference) {
    return token(reference[1] ?? "", tokens);
  }
  const mix = /^color-mix\(in srgb, (.+) (\d+(?:\.\d+)?)%, (.+)\)$/.exec(value);
  if (mix) {
    const first = resolveColor(mix[1] ?? "", tokens);
    const share = Number(mix[2]) / 100;
    const second = resolveColor(mix[3] ?? "", tokens);
    return [
      first[0] * share + second[0] * (1 - share),
      first[1] * share + second[1] * (1 - share),
      first[2] * share + second[2] * (1 - share),
    ];
  }
  throw new Error(`This test cannot read the colour "${value}".`);
}

function token(name: string, tokens: Declarations): Rgb {
  const value = tokens.get(name);
  if (value === undefined) {
    throw new Error(`tokens.css does not define ${name}`);
  }
  return resolveColor(value, tokens);
}

function luminance(color: Rgb): number {
  const [red, green, blue] = color.map((channel) => {
    const share = channel / 255;
    return share <= 0.04045 ? share / 12.92 : ((share + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * (red ?? 0) + 0.7152 * (green ?? 0) + 0.0722 * (blue ?? 0);
}

/** The WCAG 2 contrast ratio of two opaque colours. */
function contrast(a: Rgb, b: Rgb): number {
  const lighter = Math.max(luminance(a), luminance(b));
  const darker = Math.min(luminance(a), luminance(b));
  return (lighter + 0.05) / (darker + 0.05);
}

const textTokens = [
  "--text",
  "--text-2",
  "--accent-ink",
  "--success-ink",
  "--warning-ink",
  "--danger-ink",
  "--info-ink",
];
const backgrounds = ["--bg", "--bg-elev", "--surface-strong"];
const softPairs = [
  { ink: "--success-ink", soft: "--success-soft" },
  { ink: "--warning-ink", soft: "--warning-soft" },
  { ink: "--danger-ink", soft: "--danger-soft" },
  { ink: "--info-ink", soft: "--info-soft" },
  { ink: "--accent-ink", soft: "--accent-soft" },
];

describe("tokens.css", () => {
  it("is read as real text by this test", () => {
    expect(tokensCss).toContain("--accent-ink");
  });

  it("holds the dark values twice, with the same declarations", () => {
    expect(tokensCss).toMatch(
      /@media \(prefers-color-scheme: dark\)\s*\{\s*:root:not\(\[data-theme="light"\]\)\s*\{/,
    );
    expect(darkByAttribute.size).toBeGreaterThan(0);
    expect([...darkByMedia]).toEqual([...darkByAttribute]);
  });

  it("sets color-scheme for each theme", () => {
    expect(light.get("color-scheme")).toBe("light");
    expect(darkByAttribute.get("color-scheme")).toBe("dark");
  });
});

describe.each(themes)("contrast in the $theme theme", ({ tokens }) => {
  const pairs = textTokens.flatMap((text) =>
    backgrounds.map((background) => ({ text, background })),
  );

  it.each(pairs)(
    "$text on $background is at least 4.5:1",
    ({ text, background }) => {
      expect(
        contrast(token(text, tokens), token(background, tokens)),
      ).toBeGreaterThanOrEqual(4.5);
    },
  );

  it.each(["--accent", "--accent-2"])(
    "white on %s is at least 4.5:1",
    (accent) => {
      expect(contrast(WHITE, token(accent, tokens))).toBeGreaterThanOrEqual(
        4.5,
      );
    },
  );

  it.each(softPairs)("$ink on $soft is at least 4.5:1", ({ ink, soft }) => {
    expect(
      contrast(token(ink, tokens), token(soft, tokens)),
    ).toBeGreaterThanOrEqual(4.5);
  });

  it.each(backgrounds)(
    "--control-border against %s is at least 3:1 for the edge of a control",
    (background) => {
      expect(
        contrast(token("--control-border", tokens), token(background, tokens)),
      ).toBeGreaterThanOrEqual(3);
    },
  );

  it("--accent-ink against --bg is at least 3:1 for the focus outline", () => {
    expect(
      contrast(token("--accent-ink", tokens), token("--bg", tokens)),
    ).toBeGreaterThanOrEqual(3);
  });
});

// The status chips (.chip-<tone> in app.css) put these inks on these
// backgrounds. A chip is small text, so each pair has to pass in the light
// block and in both dark blocks. Vitest blanks app.css, so the pairs are
// named here: change a chip's colours there and here together.
const chipThemes = [
  { theme: "light", tokens: light },
  { theme: "dark by attribute", tokens: new Map([...light, ...darkByAttribute]) },
  { theme: "dark by media query", tokens: new Map([...light, ...darkByMedia]) },
];
const chipPairs = [
  { tone: "neutral", ink: "--text-2", background: "--surface-strong" },
  { tone: "info", ink: "--info-ink", background: "--info-soft" },
  { tone: "success", ink: "--success-ink", background: "--success-soft" },
  { tone: "warning", ink: "--warning-ink", background: "--warning-soft" },
  { tone: "danger", ink: "--danger-ink", background: "--danger-soft" },
];

describe.each(chipThemes)("the status chips in the $theme theme", ({ tokens }) => {
  it.each(chipPairs)(
    "the $tone chip ($ink on $background) is at least 4.5:1",
    ({ ink, background }) => {
      expect(
        contrast(token(ink, tokens), token(background, tokens)),
      ).toBeGreaterThanOrEqual(4.5);
    },
  );
});
