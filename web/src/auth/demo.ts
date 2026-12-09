import { isRecord, isStringArray } from "../lib/guards";

// Demo sign-in talks to the dev token issuer through the dev server's /idp
// proxy. Every failure becomes an Error with a plain message for the page.

export interface DemoUser {
  username: string;
  name: string;
  groups: string[];
}

const USERS_FAILED = "Could not load the demo users.";
const TOKEN_FAILED = "Could not sign in. Try again.";

function idpUrl(path: string): URL {
  // An absolute URL, because Node's fetch (the tests) needs one.
  return new URL(`/idp${path}`, window.location.origin);
}

function isDemoUser(value: unknown): value is DemoUser {
  return (
    isRecord(value) &&
    typeof value.username === "string" &&
    value.username !== "" &&
    typeof value.name === "string" &&
    isStringArray(value.groups)
  );
}

/** The users of the dev token issuer: GET /idp/users. */
export async function listDemoUsers(): Promise<DemoUser[]> {
  let body: unknown;
  try {
    const response = await fetch(idpUrl("/users"), {
      headers: { Accept: "application/json" },
    });
    if (!response.ok) {
      throw new Error(`The token issuer answered ${String(response.status)}.`);
    }
    body = await response.json();
  } catch (error) {
    throw new Error(USERS_FAILED, { cause: error });
  }
  if (!Array.isArray(body) || !body.every(isDemoUser)) {
    throw new Error(USERS_FAILED);
  }
  return body;
}

/** A token for one demo user: POST /idp/token with a form body. */
export async function demoToken(username: string): Promise<string> {
  let body: unknown;
  try {
    const response = await fetch(idpUrl("/token"), {
      method: "POST",
      headers: { Accept: "application/json" },
      body: new URLSearchParams({ username }),
    });
    if (!response.ok) {
      throw new Error(`The token issuer answered ${String(response.status)}.`);
    }
    body = await response.json();
  } catch (error) {
    throw new Error(TOKEN_FAILED, { cause: error });
  }
  if (
    !isRecord(body) ||
    typeof body.access_token !== "string" ||
    body.access_token === ""
  ) {
    throw new Error(TOKEN_FAILED);
  }
  return body.access_token;
}
