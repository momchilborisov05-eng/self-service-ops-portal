import { useQueryClient } from "@tanstack/react-query";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { ReactNode } from "react";

import { setUnauthorizedHandler } from "../api/client";
import { demoToken } from "./demo";
import { forgetOidcUser, getAuthMode } from "./oidc";
import { isAdmin, isApprover } from "./roles";
import {
  clearStoredSession,
  decodeSession,
  pruneStoredSession,
  readStoredSession,
  storeSession,
} from "./session";
import type { Session } from "./session";

export interface AuthContextValue {
  session: Session | null;
  /** Signs in as one of the dev token issuer's users. Rejects on failure. */
  signInDemo: (username: string) => Promise<void>;
  /** Signs in with a session that is already complete (the OIDC callback). */
  signInWithSession: (session: Session) => void;
  /** Signs out. With "expired" it does nothing when nobody is signed in. */
  signOut: (reason?: "expired") => void;
  /** "expired" after the session ran out, until the next sign-in. */
  signOutReason: "expired" | null;
  /** True after the user pressed Sign out, until the next sign-in. */
  signedOutByUser: boolean;
  isApprover: boolean;
  isAdmin: boolean;
}

interface AuthState {
  session: Session | null;
  lastSignOut: "expired" | "user" | null;
}

/** The state for the first render. It reads storage and changes nothing. */
function loadState(): AuthState {
  const stored = readStoredSession();
  return {
    session: stored.session,
    lastSignOut: stored.expired ? "expired" : null,
  };
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [state, setState] = useState(loadState);
  // The session as the event handlers see it: always current, also between
  // a sign-in and the render that follows it.
  const sessionRef = useRef(state.session);

  useEffect(() => {
    pruneStoredSession();
  }, []);

  /** Data loaded for one user must never be shown to the next. */
  const resetQueries = useCallback(() => {
    void queryClient.cancelQueries();
    queryClient.clear();
  }, [queryClient]);

  const signInWithSession = useCallback(
    (session: Session) => {
      sessionRef.current = session;
      storeSession(session);
      resetQueries();
      setState({ session, lastSignOut: null });
    },
    [resetQueries],
  );

  const signInDemo = useCallback(
    async (username: string) => {
      const token = await demoToken(username);
      signInWithSession(decodeSession(token));
    },
    [signInWithSession],
  );

  const signOut = useCallback(
    (reason?: "expired") => {
      if (sessionRef.current === null) {
        return;
      }
      sessionRef.current = null;
      clearStoredSession();
      resetQueries();
      setState({ session: null, lastSignOut: reason ?? "user" });
      if (getAuthMode() === "oidc") {
        void forgetOidcUser();
      }
    },
    [resetQueries],
  );

  useEffect(() => {
    setUnauthorizedHandler((token) => {
      // A late 401 for the previous user's token says nothing about the
      // session of the user who is signed in now.
      if (sessionRef.current?.token === token) {
        signOut("expired");
      }
    });
    return () => {
      setUnauthorizedHandler(null);
    };
  }, [signOut]);

  const value = useMemo<AuthContextValue>(() => {
    const groups = state.session?.groups ?? [];
    return {
      session: state.session,
      signInDemo,
      signInWithSession,
      signOut,
      signOutReason: state.lastSignOut === "expired" ? "expired" : null,
      signedOutByUser: state.lastSignOut === "user",
      isApprover: isApprover(groups),
      isAdmin: isAdmin(groups),
    };
  }, [state, signInDemo, signInWithSession, signOut]);

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (value === null) {
    throw new Error("useAuth needs an AuthProvider above it.");
  }
  return value;
}
