import { Link, Navigate, Outlet, useLocation } from "react-router";

import { usePageTitle } from "../lib/usePageTitle";
import { useAuth } from "./AuthProvider";
import { signInState } from "./returnTo";

/**
 * Lets signed-in users through and sends everyone else to /signin. The
 * requested page goes along in router state, except after a manual sign-out:
 * the next user then starts at the catalog.
 */
export function RequireAuth() {
  const { session, signedOutByUser } = useAuth();
  const location = useLocation();

  if (session === null) {
    return (
      <Navigate
        to="/signin"
        replace
        state={signedOutByUser ? null : signInState(location)}
      />
    );
  }
  return <Outlet />;
}

/**
 * Lets approvers or admins through. Everyone else stays on the address and
 * sees the no-access page inside the layout. The API enforces the same rule:
 * this only keeps people away from pages that would show them nothing.
 */
export function RequireRole({ role }: { role: "approver" | "admin" }) {
  const { isApprover, isAdmin } = useAuth();
  const allowed = role === "approver" ? isApprover : isAdmin;

  return allowed ? <Outlet /> : <NoAccess />;
}

function NoAccess() {
  usePageTitle("No access");

  return (
    <section className="page">
      <h1>No access</h1>
      <p className="lead">You don&apos;t have access to this page.</p>
      <p>
        <Link to="/catalog">Go to the catalog</Link>
      </p>
    </section>
  );
}
