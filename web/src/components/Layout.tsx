import { useEffect, useRef } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router";

import { useAuth } from "../auth/AuthProvider";
import { ErrorBoundary } from "./ErrorBoundary";
import { RoleBadges } from "./RoleBadge";
import { ThemeToggle } from "./ThemeToggle";

/** The frame around every page: top bar, main area and footer. */
export function Layout() {
  const { session, signOut, isApprover, isAdmin } = useAuth();
  const { pathname } = useLocation();
  const mainRef = useRef<HTMLElement>(null);
  const shownPath = useRef(pathname);
  const userHasActed = useRef(false);

  // Redirects while the app loads also change the path. Only a page change
  // that follows a key press or a click counts as navigation by the user.
  useEffect(() => {
    function markActed() {
      userHasActed.current = true;
    }
    window.addEventListener("keydown", markActed, true);
    window.addEventListener("pointerdown", markActed, true);
    return () => {
      window.removeEventListener("keydown", markActed, true);
      window.removeEventListener("pointerdown", markActed, true);
    };
  }, []);

  // After navigation, focus moves to the new page, so a keyboard or screen
  // reader user continues there and not in the top bar.
  useEffect(() => {
    if (shownPath.current === pathname) {
      return;
    }
    shownPath.current = pathname;
    if (userHasActed.current) {
      mainRef.current?.focus();
    }
  }, [pathname]);

  return (
    <div className="app">
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <div className="backdrop" aria-hidden="true">
        <div className="glow glow-a" />
        <div className="glow glow-b" />
      </div>

      <header className="topbar">
        <div className="topbar-inner">
          <div className="brand-group">
            <Link className="brand" to="/catalog">
              <svg
                className="brand-mark"
                viewBox="0 0 32 32"
                aria-hidden="true"
                focusable="false"
              >
                <path
                  d="M10.5 22.5v-13l11 13v-13"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="3"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              </svg>
              <span className="brand-name">Northwind Ops Portal</span>
            </Link>
            <span className="badge badge-warning">Demo</span>
          </div>

          {session && (
            <nav className="nav" aria-label="Main">
              <NavLink className="nav-link" to="/catalog">
                Catalog
              </NavLink>
              <NavLink className="nav-link" to="/requests">
                My requests
              </NavLink>
              {isApprover && (
                <NavLink className="nav-link" to="/approvals">
                  Approvals
                </NavLink>
              )}
              {isAdmin && (
                <NavLink className="nav-link" to="/audit">
                  Audit log
                </NavLink>
              )}
            </nav>
          )}

          <div className="topbar-actions">
            {session && (
              <>
                <span className="user">
                  <span className="user-name">{session.name}</span>{" "}
                  <RoleBadges groups={session.groups} />
                </span>
                <button
                  type="button"
                  className="btn btn-secondary"
                  onClick={() => {
                    signOut();
                  }}
                >
                  Sign out
                </button>
              </>
            )}
            <ThemeToggle />
          </div>
        </div>
      </header>

      <main id="main" className="main" tabIndex={-1} ref={mainRef}>
        <ErrorBoundary key={pathname}>
          <Outlet />
        </ErrorBoundary>
      </main>

      <footer className="footer">
        <p>Demo company. Jira and Rundeck are simulated locally.</p>
      </footer>
    </div>
  );
}
