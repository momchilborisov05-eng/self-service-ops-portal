import { describe, expect, it, vi } from "vitest";

import {
  alice,
  bob,
  makeToken,
  secondsFromNow,
  sessionFor,
  tokenFor,
} from "../test/fixtures";
import {
  clearStoredSession,
  decodeSession,
  isExpired,
  pruneStoredSession,
  readStoredSession,
  SESSION_KEY,
  storeSession,
} from "./session";

const EXP = 1_900_000_000;

/** A token whose payload part is this text, base64-encoded as it is. */
function tokenWithRawPayload(binary: string): string {
  const payload = btoa(binary)
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "");
  return `eyJhbGciOiJub25lIn0.${payload}.`;
}

describe("decodeSession", () => {
  it("reads sub, name, groups and the expiry from Bob's token", () => {
    const token = tokenFor(bob, { exp: EXP });

    expect(decodeSession(token)).toEqual({
      token,
      sub: "u-bob",
      name: "Bob Ivanov",
      groups: ["approvers"],
      expiresAt: EXP * 1000,
    });
  });

  it("keeps a name in Cyrillic with an emoji", () => {
    const token = makeToken({
      sub: "u-ivan",
      exp: EXP,
      name: "Иван Петров 🚀",
      groups: [],
    });

    expect(decodeSession(token).name).toBe("Иван Петров 🚀");
  });

  it.each([
    { name: "missing", claims: {} },
    { name: "empty", claims: { name: "" } },
    { name: "not a string", claims: { name: 42 } },
  ])("falls back to sub when the name is $name", ({ claims }) => {
    const token = makeToken({ sub: "u-dana", exp: EXP, ...claims });

    expect(decodeSession(token).name).toBe("u-dana");
  });

  it.each([
    { name: "missing", claims: {} },
    { name: "a string", claims: { groups: "approvers" } },
    { name: "a list with a number in it", claims: { groups: ["admins", 7] } },
    { name: "null", claims: { groups: null } },
  ])("gives no groups when the claim is $name", ({ claims }) => {
    const token = makeToken({ sub: "u-dana", exp: EXP, ...claims });

    expect(decodeSession(token).groups).toEqual([]);
  });

  it.each([
    { name: "has two parts", token: tokenFor(bob).slice(0, -1) },
    { name: "has four parts", token: `${tokenFor(bob)}.extra` },
    { name: "has a payload that is not base64url", token: "a.***." },
    {
      name: "has a payload that is not JSON",
      token: tokenWithRawPayload("not json"),
    },
    {
      name: "has a payload that is not UTF-8",
      token: tokenWithRawPayload("\xff\xfe"),
    },
    { name: "has a list as its payload", token: makeToken(["u-bob"]) },
    { name: "has null as its payload", token: makeToken(null) },
    { name: "has no sub", token: makeToken({ exp: EXP }) },
    { name: "has an empty sub", token: makeToken({ sub: "", exp: EXP }) },
    {
      name: "has a sub that is not a string",
      token: makeToken({ sub: 7, exp: EXP }),
    },
    { name: "has no exp", token: makeToken({ sub: "u-bob" }) },
    {
      name: "has an exp that is a string",
      token: makeToken({ sub: "u-bob", exp: "1900000000" }),
    },
    {
      name: "has an exp that is null",
      token: makeToken({ sub: "u-bob", exp: null }),
    },
  ])("throws when the token $name", ({ token }) => {
    expect(() => decodeSession(token)).toThrow(Error);
  });
});

describe("isExpired", () => {
  const session = sessionFor(alice, { exp: EXP });

  it("is false one millisecond before expiresAt", () => {
    expect(isExpired(session, session.expiresAt - 1)).toBe(false);
  });

  it("is true at expiresAt and one millisecond after it", () => {
    expect(isExpired(session, session.expiresAt)).toBe(true);
    expect(isExpired(session, session.expiresAt + 1)).toBe(true);
  });

  it("uses the current time when none is given", () => {
    expect(isExpired(sessionFor(alice))).toBe(false);
    expect(isExpired(sessionFor(alice, { exp: secondsFromNow(-60) }))).toBe(
      true,
    );
  });
});

describe("the stored session", () => {
  it("round-trips through sessionStorage under ops-session", () => {
    const session = sessionFor(bob);

    storeSession(session);

    expect(SESSION_KEY).toBe("ops-session");
    expect(window.sessionStorage.getItem("ops-session")).toBe(
      JSON.stringify(session),
    );
    expect(readStoredSession()).toEqual({ session, expired: false });
  });

  it("is empty when nothing is stored", () => {
    expect(readStoredSession()).toEqual({ session: null, expired: false });
  });

  it("reports an expired session without returning it", () => {
    storeSession(sessionFor(bob, { exp: secondsFromNow(-1) }));

    expect(readStoredSession()).toEqual({ session: null, expired: true });
  });

  it.each([
    { name: "not JSON", value: "{not json" },
    { name: "a JSON string", value: '"alice"' },
    { name: "null", value: "null" },
    {
      name: "a session without a token",
      value: JSON.stringify({ ...sessionFor(bob), token: "" }),
    },
    {
      name: "a session with groups that are not strings",
      value: JSON.stringify({ ...sessionFor(bob), groups: [1] }),
    },
    {
      name: "a session with an expiry that is not a number",
      value: JSON.stringify({ ...sessionFor(bob), expiresAt: "soon" }),
    },
  ])("ignores a stored value that is $name", ({ value }) => {
    window.sessionStorage.setItem(SESSION_KEY, value);

    expect(readStoredSession()).toEqual({ session: null, expired: false });
  });

  it("prunes a corrupt entry and an expired one, and keeps a valid one", () => {
    window.sessionStorage.setItem(SESSION_KEY, "{not json");
    pruneStoredSession();
    expect(window.sessionStorage.getItem(SESSION_KEY)).toBeNull();

    storeSession(sessionFor(bob, { exp: secondsFromNow(-1) }));
    pruneStoredSession();
    expect(window.sessionStorage.getItem(SESSION_KEY)).toBeNull();

    const session = sessionFor(bob);
    storeSession(session);
    pruneStoredSession();
    expect(readStoredSession()).toEqual({ session, expired: false });
  });

  it("is removed by clearStoredSession", () => {
    storeSession(sessionFor(bob));

    clearStoredSession();

    expect(window.sessionStorage.getItem(SESSION_KEY)).toBeNull();
  });

  it("is empty when the browser blocks storage", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("storage is blocked");
    });

    expect(readStoredSession()).toEqual({ session: null, expired: false });
  });

  it("does not throw when the browser refuses to write or remove", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("storage is full");
    });
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
      throw new Error("storage is blocked");
    });

    expect(() => {
      storeSession(sessionFor(bob));
      clearStoredSession();
      pruneStoredSession();
    }).not.toThrow();
  });
});
