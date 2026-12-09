import { useQuery } from "@tanstack/react-query";
import { useState } from "react";

import { useAuth } from "../auth/AuthProvider";
import { listDemoUsers } from "../auth/demo";
import { Alert } from "./Alert";
import { RoleBadges } from "./RoleBadge";

/** Demo sign-in: one button per user of the dev token issuer. */
export function UserPicker() {
  const { signInDemo } = useAuth();
  const users = useQuery({
    queryKey: ["demo-users"],
    queryFn: listDemoUsers,
    retry: false,
  });
  const [signingIn, setSigningIn] = useState(false);
  const [signInFailed, setSignInFailed] = useState(false);

  async function choose(username: string) {
    setSigningIn(true);
    setSignInFailed(false);
    try {
      // On success the sign-in page redirects and this component is gone.
      await signInDemo(username);
    } catch {
      setSignInFailed(true);
      setSigningIn(false);
    }
  }

  if (users.isPending) {
    return (
      <div className="picker" aria-busy="true">
        <p className="picker-note">Loading the demo users…</p>
        <div className="picker-list" aria-hidden="true">
          <div className="skeleton picker-skeleton" />
          <div className="skeleton picker-skeleton" />
          <div className="skeleton picker-skeleton" />
        </div>
      </div>
    );
  }

  if (users.isError) {
    return (
      <div className="picker">
        <Alert tone="danger">
          <p>{users.error.message}</p>
          <p>
            Start the dev stack with <code>go run ./cmd/devstack</code>, then
            try again.
          </p>
        </Alert>
        <button
          type="button"
          className="btn btn-secondary"
          onClick={() => {
            void users.refetch();
          }}
        >
          Retry
        </button>
      </div>
    );
  }

  if (users.data.length === 0) {
    return (
      <div className="picker">
        <p className="picker-note">The dev stack has no demo users.</p>
      </div>
    );
  }

  return (
    <div className="picker">
      {signInFailed && <Alert tone="danger">Could not sign in. Try again.</Alert>}
      <ul className="picker-list">
        {users.data.map((user) => (
          <li key={user.username}>
            <button
              type="button"
              className="picker-user"
              disabled={signingIn}
              onClick={() => {
                void choose(user.username);
              }}
            >
              <span className="picker-avatar" aria-hidden="true">
                {user.name.charAt(0).toUpperCase()}
              </span>
              <span className="picker-name">{user.name}</span>{" "}
              <RoleBadges groups={user.groups} />
            </button>
          </li>
        ))}
      </ul>
    </div>
  );
}
