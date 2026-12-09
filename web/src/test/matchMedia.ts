/**
 * jsdom has no matchMedia. This installs one that answers only the question
 * the app asks: does the OS prefer a dark colour scheme?
 */
export function installMatchMedia(prefersDark: boolean): void {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    writable: true,
    value: (query: string) => ({
      matches: prefersDark && query === "(prefers-color-scheme: dark)",
      media: query,
    }),
  });
}
