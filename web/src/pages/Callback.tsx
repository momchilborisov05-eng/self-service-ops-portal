import { useEffect, useState } from "react";
import { Link, Navigate } from "react-router";

import { useAuth } from "../auth/AuthProvider";
import { completeOidcSignIn, getAuthMode } from "../auth/oidc";
import { Alert } from "../components/Alert";
import { usePageTitle } from "../lib/usePageTitle";

/**
 * Where the identity provider sends the browser back after sign-in. Demo
 * mode has no such step, so there the page only leads back to /signin.
 */
export function Callback() {
  const { session, signInWithSession } = useAuth();
  const [failed, setFailed] = useState(false);
  const mode = getAuthMode();
  usePageTitle("Signing in");

  useEffect(() => {
    if (mode !== "oidc") {
      return;
    }
    let active = true;
    completeOidcSignIn().then(
      (next) => {
        if (active) {
          signInWithSession(next);
        }
      },
      () => {
        if (active) {
          setFailed(true);
        }
      },
    );
    return () => {
      active = false;
    };
  }, [mode, signInWithSession]);

  if (mode !== "oidc") {
    return <Navigate to="/signin" replace />;
  }
  if (session !== null) {
    return <Navigate to="/catalog" replace />;
  }

  return (
    <section className="page page-narrow">
      <div className="card">
        <h1>Signing in</h1>
        {failed ? (
          <>
            <Alert tone="danger">Sign-in failed. Try again.</Alert>
            <p>
              <Link to="/signin">Back to sign in</Link>
            </p>
          </>
        ) : (
          <p className="lead">One moment.</p>
        )}
      </div>
    </section>
  );
}
