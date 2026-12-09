import { isRecord, isStringArray } from "../lib/guards";

/** Who is signed in, as the app keeps it for one browser tab. */
export interface Session {
  /** The bearer token the API checks on every call. */
  token: string;
  sub: string;
  name: string;
  groups: string[];
  /** When the token stops working, in milliseconds since the Unix epoch. */
  expiresAt: number;
}

export const SESSION_KEY = "ops-session";

/** Decodes one base64url part of a JWT as UTF-8 text. */
function decodeBase64Url(part: string): string {
  const base64 = part.replaceAll("-", "+").replaceAll("_", "/");
  const binary = atob(base64.padEnd(Math.ceil(base64.length / 4) * 4, "="));
  const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
  return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
}

function readPayload(part: string): Record<string, unknown> {
  let payload: unknown;
  try {
    payload = JSON.parse(decodeBase64Url(part));
  } catch (error) {
    throw new Error("The token's payload cannot be read.", { cause: error });
  }
  if (!isRecord(payload)) {
    throw new Error("The token's payload is not a JSON object.");
  }
  return payload;
}

/**
 * Reads the session out of a JWT's payload. It does not check the signature:
 * the API does that on every call, and the app only needs to know who is
 * signed in and until when.
 */
export function decodeSession(token: string): Session {
  const parts = token.split(".");
  if (parts.length !== 3) {
    throw new Error("The token is not a JWT.");
  }
  const { sub, name, groups, exp } = readPayload(parts[1] ?? "");
  if (typeof sub !== "string" || sub === "") {
    throw new Error("The token has no subject.");
  }
  if (typeof exp !== "number" || !Number.isFinite(exp)) {
    throw new Error("The token has no expiry time.");
  }
  return {
    token,
    sub,
    name: typeof name === "string" && name !== "" ? name : sub,
    groups: isStringArray(groups) ? groups : [],
    expiresAt: exp * 1000,
  };
}

export function isExpired(s: Session, now = Date.now()): boolean {
  return now >= s.expiresAt;
}

/** The stored value as a session, or null when it has another shape. */
function toSession(value: unknown): Session | null {
  if (!isRecord(value)) {
    return null;
  }
  const { token, sub, name, groups, expiresAt } = value;
  if (
    typeof token !== "string" ||
    token === "" ||
    typeof sub !== "string" ||
    sub === "" ||
    typeof name !== "string" ||
    !isStringArray(groups) ||
    typeof expiresAt !== "number" ||
    !Number.isFinite(expiresAt)
  ) {
    return null;
  }
  return { token, sub, name, groups, expiresAt };
}

// A browser can refuse storage access (blocked site data, a full quota).
// The app then works without a stored session instead of failing.

function readRaw(): string | null {
  try {
    return window.sessionStorage.getItem(SESSION_KEY);
  } catch {
    return null;
  }
}

export interface StoredSession {
  session: Session | null;
  /** True when a well-formed session was found, but it has run out. */
  expired: boolean;
}

/** Reads the stored session. It changes nothing in storage. */
export function readStoredSession(now = Date.now()): StoredSession {
  const raw = readRaw();
  if (raw === null) {
    return { session: null, expired: false };
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return { session: null, expired: false };
  }
  const session = toSession(parsed);
  if (session === null) {
    return { session: null, expired: false };
  }
  if (isExpired(session, now)) {
    return { session: null, expired: true };
  }
  return { session, expired: false };
}

export function storeSession(session: Session): void {
  try {
    window.sessionStorage.setItem(SESSION_KEY, JSON.stringify(session));
  } catch {
    // Without storage the session lasts until the tab reloads.
  }
}

export function clearStoredSession(): void {
  try {
    window.sessionStorage.removeItem(SESSION_KEY);
  } catch {
    // Nothing was stored, so there is nothing to clear.
  }
}

/** Removes a stored session that is corrupt or has run out. */
export function pruneStoredSession(now = Date.now()): void {
  if (readRaw() !== null && readStoredSession(now).session === null) {
    clearStoredSession();
  }
}
