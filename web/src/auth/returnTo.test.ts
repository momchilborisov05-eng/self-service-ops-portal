import { describe, expect, it } from "vitest";

import { readReturnTo, signInState } from "./returnTo";

describe("signInState", () => {
  it("keeps the path, the query and the hash of the page that was asked for", () => {
    expect(
      signInState({ pathname: "/requests", search: "?mine=true", hash: "#top" }),
    ).toEqual({ from: "/requests?mine=true#top" });
  });

  it("keeps a plain path as it is", () => {
    expect(signInState({ pathname: "/audit", search: "", hash: "" })).toEqual({
      from: "/audit",
    });
  });
});

describe("readReturnTo", () => {
  it.each([
    "/requests",
    "/requests?mine=true",
    "/requests/r-1#events",
    "/new/vm",
    "/",
    "/signing-key",
  ])("returns the in-app path %s", (from) => {
    expect(readReturnTo({ from })).toBe(from);
  });

  it.each([
    ["no state", null],
    ["undefined state", undefined],
    ["a string as state", "/requests"],
    ["state without from", { to: "/requests" }],
    ["a from that is not a string", { from: 42 }],
    ["an empty from", { from: "" }],
    ["a relative path", { from: "requests" }],
    ["an absolute URL", { from: "https://example.com/requests" }],
    ["a protocol-relative URL", { from: "//example.com/requests" }],
    ["a path with a backslash", { from: "/\\example.com" }],
    ["a script URL", { from: "javascript:alert(1)" }],
    ["the sign-in page", { from: "/signin" }],
    ["the sign-in page with a query", { from: "/signin?next=/audit" }],
    ["the sign-in page with a trailing slash", { from: "/signin/" }],
    ["the sign-in page in other letter case", { from: "/SignIn" }],
    ["the callback page", { from: "/callback?code=abc&state=def" }],
    ["the callback page with a hash", { from: "/callback#x" }],
  ])("falls back to the catalog for %s", (_name, state) => {
    expect(readReturnTo(state)).toBe("/catalog");
  });
});
