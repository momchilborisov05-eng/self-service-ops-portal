import { UserManager } from "oidc-client-ts";

import { isStringArray } from "../lib/guards";
import type { Session } from "./session";

// OIDC sign-in for a real identity provider. Phase 1 runs in demo mode, so
// only the settings and mapOidcUser are under test here.

export type AuthMode = "demo" | "oidc";

/** "oidc" only when VITE_AUTH_MODE says exactly that. Demo otherwise. */
export function getAuthMode(): AuthMode {
  return import.meta.env.VITE_AUTH_MODE === "oidc" ? "oidc" : "demo";
}

export interface OidcSettings {
  authority: string;
  clientId: string;
  /** The token claim that lists the user's groups. */
  groupsClaim: string;
}

const DEFAULT_GROUPS_CLAIM = "groups";

/** The OIDC settings, or null when the authority or the client id is not set. */
export function getOidcSettings(): OidcSettings | null {
  const authority = import.meta.env.VITE_OIDC_AUTHORITY;
  const clientId = import.meta.env.VITE_OIDC_CLIENT_ID;
  const groupsClaim = import.meta.env.VITE_OIDC_GROUPS_CLAIM;
  if (
    authority === undefined ||
    authority === "" ||
    clientId === undefined ||
    clientId === ""
  ) {
    return null;
  }
  return {
    authority,
    clientId,
    groupsClaim:
      groupsClaim === undefined || groupsClaim === ""
        ? DEFAULT_GROUPS_CLAIM
        : groupsClaim,
  };
}

/** Turns the identity provider's user into the app's session. */
export function mapOidcUser(
  u: {
    access_token: string;
    expires_at?: number;
    profile: Record<string, unknown>;
  },
  groupsClaim = DEFAULT_GROUPS_CLAIM,
): Session {
  const { sub, name } = u.profile;
  if (typeof sub !== "string" || sub === "") {
    throw new Error("The identity provider sent no subject.");
  }
  if (u.expires_at === undefined) {
    throw new Error("The identity provider sent no expiry time.");
  }
  const groups = u.profile[groupsClaim];
  return {
    token: u.access_token,
    sub,
    name: typeof name === "string" && name !== "" ? name : sub,
    groups: isStringArray(groups) ? groups : [],
    expiresAt: u.expires_at * 1000,
  };
}

function requireSettings(): OidcSettings {
  const settings = getOidcSettings();
  if (settings === null) {
    throw new Error("OIDC sign-in is not set up.");
  }
  return settings;
}

let userManager: UserManager | null = null;

/** The one UserManager of the app, created on first use. */
export function getUserManager(): UserManager {
  if (userManager === null) {
    const settings = requireSettings();
    const { origin } = window.location;
    userManager = new UserManager({
      authority: settings.authority,
      client_id: settings.clientId,
      redirect_uri: `${origin}/callback`,
      response_type: "code",
      scope: "openid profile email",
      post_logout_redirect_uri: `${origin}/signin`,
    });
  }
  return userManager;
}

/** Sends the browser to the identity provider's sign-in page. */
export async function startOidcSignIn(): Promise<void> {
  await getUserManager().signinRedirect();
}

let pendingCallback: Promise<Session> | null = null;

/**
 * Finishes the sign-in on /callback. The provider's code works only once, so
 * a second call (React's strict mode runs effects twice) gets the same answer.
 */
export function completeOidcSignIn(): Promise<Session> {
  pendingCallback ??= (async () => {
    const { groupsClaim } = requireSettings();
    const user = await getUserManager().signinRedirectCallback();
    return mapOidcUser(user, groupsClaim);
  })();
  return pendingCallback;
}

/** Drops the user the OIDC library keeps, after a local sign-out. */
export async function forgetOidcUser(): Promise<void> {
  try {
    await getUserManager().removeUser();
  } catch {
    // The app's own session is already gone. A user left behind in the
    // library's store is never read without a new sign-in.
  }
}
