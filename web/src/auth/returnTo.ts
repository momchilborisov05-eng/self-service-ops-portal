import { isRecord } from "../lib/guards";

// Where to go after sign-in. The requested page travels in router state,
// never in the URL, so a link cannot send a user somewhere after sign-in.

const HOME = "/catalog";
const NEVER_RETURN_TO = ["/signin", "/callback"];

export interface SignInState {
  from: string;
}

/** The router state for the redirect to /signin from a protected page. */
export function signInState(location: {
  pathname: string;
  search: string;
  hash: string;
}): SignInState {
  return { from: location.pathname + location.search + location.hash };
}

/**
 * The page to open after sign-in: the one kept in router state when it is a
 * path inside the app, otherwise the catalog.
 */
export function readReturnTo(state: unknown): string {
  if (!isRecord(state) || typeof state.from !== "string") {
    return HOME;
  }
  const { from } = state;
  if (!from.startsWith("/") || from.startsWith("//") || from.includes("\\")) {
    return HOME;
  }
  const pathname = (/^[^?#]*/.exec(from)?.[0] ?? "")
    .toLowerCase()
    .replace(/\/+$/, "");
  return NEVER_RETURN_TO.includes(pathname) ? HOME : from;
}
