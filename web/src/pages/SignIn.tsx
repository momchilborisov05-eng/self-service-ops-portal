import { useState } from "react";
import { Navigate, useLocation } from "react-router";

import { useAuth } from "../auth/AuthProvider";
import { getAuthMode, getOidcSettings, startOidcSignIn } from "../auth/oidc";
import { readReturnTo } from "../auth/returnTo";
import { Alert } from "../components/Alert";
import { UserPicker } from "../components/UserPicker";
import { usePageTitle } from "../lib/usePageTitle";

export function SignIn() {
  const { session, signOutReason } = useAuth();
  const location = useLocation();
  usePageTitle("Sign in");

  if (session !== null) {
    const state: unknown = location.state;
    return <Navigate to={readReturnTo(state)} replace />;
  }

  return (
    <section className="page page-narrow">
      <div className="card">
        <h1>Sign in</h1>
        {signOutReason === "expired" && (
          <Alert tone="warning">Your session expired. Sign in again.</Alert>
        )}
        {getAuthMode() === "oidc" ? <OidcSignIn /> : <DemoSignIn />}
      </div>
    </section>
  );
}

function DemoSignIn() {
  return (
    <>
      <p className="lead">
        This is a demo. Pick a user to sign in as: each one has a different
        role.
      </p>
      <UserPicker />
    </>
  );
}

function OidcSignIn() {
  const [failed, setFailed] = useState(false);

  if (getOidcSettings() === null) {
    return (
      <Alert tone="danger">
        Sign-in is not set up. Set <code>VITE_OIDC_AUTHORITY</code> and{" "}
        <code>VITE_OIDC_CLIENT_ID</code>, then build the app again.
      </Alert>
    );
  }

  return (
    <>
      <p className="lead">Use your company account.</p>
      {failed && (
        <Alert tone="danger">
          Could not reach the sign-in service. Try again.
        </Alert>
      )}
      <button
        type="button"
        className="btn btn-primary"
        onClick={() => {
          setFailed(false);
          startOidcSignIn().catch(() => {
            setFailed(true);
          });
        }}
      >
        Sign in with your account
      </button>
    </>
  );
}
