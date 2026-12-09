import type { Session } from "../auth/session";

/** One of the dev token issuer's demo users. */
export interface DemoUserFixture {
  username: string;
  sub: string;
  name: string;
  email: string;
  groups: string[];
}

export const alice: DemoUserFixture = {
  username: "alice",
  sub: "u-alice",
  name: "Alice Petrova",
  email: "alice@northwind.example",
  groups: [],
};

export const bob: DemoUserFixture = {
  username: "bob",
  sub: "u-bob",
  name: "Bob Ivanov",
  email: "bob@northwind.example",
  groups: ["approvers"],
};

export const carol: DemoUserFixture = {
  username: "carol",
  sub: "u-carol",
  name: "Carol Dimitrova",
  email: "carol@northwind.example",
  groups: ["admins"],
};

export const demoUsers: DemoUserFixture[] = [alice, bob, carol];

/** The body the dev token issuer sends for GET /users. */
export const idpUsers = demoUsers.map(({ username, name, groups }) => ({
  username,
  name,
  groups,
}));

export const TOKEN_ISSUER = "http://127.0.0.1:9000";
export const TOKEN_AUDIENCE = "ops-portal";

export interface TokenOptions {
  /** Expiry in Unix seconds. Default: one hour from now, like the dev issuer. */
  exp?: number;
}

/** Unix seconds, this many seconds from now. A negative number is in the past. */
export function secondsFromNow(seconds: number): number {
  return Math.floor(Date.now() / 1000) + seconds;
}

function base64Url(text: string): string {
  let binary = "";
  for (const byte of new TextEncoder().encode(text)) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary)
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "");
}

/**
 * An unsigned JWT with this payload. The app never checks the signature (the
 * API does), so the third part stays empty.
 */
export function makeToken(payload: unknown): string {
  const header = base64Url(JSON.stringify({ alg: "none", typ: "JWT" }));
  return `${header}.${base64Url(JSON.stringify(payload))}.`;
}

/** A token with the claims the dev issuer writes, in the issuer's order. */
export function tokenFor(
  user: DemoUserFixture,
  options: TokenOptions = {},
): string {
  const exp = options.exp ?? secondsFromNow(3600);
  return makeToken({
    iss: TOKEN_ISSUER,
    sub: user.sub,
    aud: TOKEN_AUDIENCE,
    exp,
    iat: exp - 3600,
    name: user.name,
    email: user.email,
    preferred_username: user.username,
    groups: user.groups,
  });
}

/** The session the app holds after this user signs in with `tokenFor`. */
export function sessionFor(
  user: DemoUserFixture,
  options: TokenOptions = {},
): Session {
  const exp = options.exp ?? secondsFromNow(3600);
  return {
    token: tokenFor(user, { exp }),
    sub: user.sub,
    name: user.name,
    groups: [...user.groups],
    expiresAt: exp * 1000,
  };
}
