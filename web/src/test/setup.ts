import "@testing-library/jest-dom/vitest";

import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, vi } from "vitest";

import { installMatchMedia } from "./matchMedia";
import { server } from "./server";

// Testing Library turns React's act() checking on only when the test runner
// has global hooks. Vitest runs without globals here, so the flag is set by
// hand: a state update that a test does not wait for shows up as a warning.
Reflect.set(globalThis, "IS_REACT_ACT_ENVIRONMENT", true);

installMatchMedia(false);

beforeAll(() => {
  // A request without a handler fails the test instead of reaching the network.
  server.listen({ onUnhandledFrame: "error" });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  server.resetHandlers();
  window.sessionStorage.clear();
  window.localStorage.clear();
  delete document.documentElement.dataset.theme;
  delete document.documentElement.dataset.motion;
  installMatchMedia(false);
});

afterAll(() => {
  server.close();
});
