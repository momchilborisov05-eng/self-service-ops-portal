import { CancelledError } from "@tanstack/react-query";
import { act } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";

import { apiFetch } from "../api/client";
import {
  alice,
  bob,
  carol,
  type DemoUserFixture,
  secondsFromNow,
} from "../test/fixtures";
import {
  renderHookWithProviders,
  type RenderOptions,
  storeSessionFor,
} from "../test/render";
import { server, unauthorized } from "../test/server";
import { useAuth } from "./AuthProvider";
import { SESSION_KEY } from "./session";

function renderAuth(options?: RenderOptions) {
  return renderHookWithProviders(() => useAuth(), options);
}

function storedSession(): string | null {
  return window.sessionStorage.getItem(SESSION_KEY);
}

describe("AuthProvider on load", () => {
  it("restores an unexpired session from sessionStorage", () => {
    const stored = storeSessionFor(bob);

    const { result } = renderAuth();

    expect(result.current.session).toEqual(stored);
    expect(result.current.signOutReason).toBeNull();
    expect(storedSession()).toBe(JSON.stringify(stored));
  });

  it("drops an expired session: storage cleared, session null, reason expired", () => {
    storeSessionFor(bob, { exp: secondsFromNow(-1) });

    const { result } = renderAuth();

    expect(result.current.session).toBeNull();
    expect(result.current.signOutReason).toBe("expired");
    expect(storedSession()).toBeNull();
  });

  it("removes a corrupt stored value without a message", () => {
    window.sessionStorage.setItem(SESSION_KEY, "{not json");

    const { result } = renderAuth();

    expect(result.current.session).toBeNull();
    expect(result.current.signOutReason).toBeNull();
    expect(storedSession()).toBeNull();
  });

  it("starts signed out when nothing is stored", () => {
    const { result } = renderAuth();

    expect(result.current.session).toBeNull();
    expect(result.current.signOutReason).toBeNull();
    expect(result.current.signedOutByUser).toBe(false);
    expect(result.current.isApprover).toBe(false);
    expect(result.current.isAdmin).toBe(false);
  });
});

describe("roles", () => {
  const both: DemoUserFixture = {
    ...carol,
    groups: ["approvers", "admins"],
  };
  const nearMisses: DemoUserFixture = {
    ...alice,
    groups: ["Approvers", "admin", "admins "],
  };

  it.each([
    { user: alice, isApprover: false, isAdmin: false },
    { user: bob, isApprover: true, isAdmin: false },
    { user: carol, isApprover: false, isAdmin: true },
    { user: both, isApprover: true, isAdmin: true },
    { user: nearMisses, isApprover: false, isAdmin: false },
  ])(
    "groups $user.groups give isApprover $isApprover and isAdmin $isAdmin",
    ({ user, isApprover, isAdmin }) => {
      const { result } = renderAuth({ as: user });

      expect(result.current.isApprover).toBe(isApprover);
      expect(result.current.isAdmin).toBe(isAdmin);
    },
  );
});

describe("signInDemo", () => {
  it("gets a token for the user and stores the session", async () => {
    const { result } = renderAuth();

    await act(async () => {
      await result.current.signInDemo("bob");
    });

    expect(result.current.session).toMatchObject({
      sub: "u-bob",
      name: "Bob Ivanov",
      groups: ["approvers"],
    });
    expect(result.current.isApprover).toBe(true);
    expect(storedSession()).toBe(JSON.stringify(result.current.session));
  });

  it("rejects and stays signed out when the issuer refuses the user", async () => {
    const { result } = renderAuth();

    await act(async () => {
      await expect(result.current.signInDemo("mallory")).rejects.toThrow(
        Error,
      );
    });

    expect(result.current.session).toBeNull();
    expect(storedSession()).toBeNull();
  });

  it("resets signOutReason after an expired session", async () => {
    storeSessionFor(alice, { exp: secondsFromNow(-1) });
    const { result } = renderAuth();
    expect(result.current.signOutReason).toBe("expired");

    await act(async () => {
      await result.current.signInDemo("alice");
    });

    expect(result.current.session?.sub).toBe("u-alice");
    expect(result.current.signOutReason).toBeNull();
  });
});

describe("signOut", () => {
  it("clears the session and remembers that the user chose it", () => {
    const { result } = renderAuth({ as: bob });

    act(() => {
      result.current.signOut();
    });

    expect(result.current.session).toBeNull();
    expect(result.current.signOutReason).toBeNull();
    expect(result.current.signedOutByUser).toBe(true);
    expect(storedSession()).toBeNull();
  });

  it("with the reason expired does nothing when nobody is signed in", () => {
    const { result } = renderAuth();

    act(() => {
      result.current.signOut("expired");
    });

    expect(result.current.signOutReason).toBeNull();
    expect(result.current.signedOutByUser).toBe(false);
  });

  it("with the reason expired does not replace a manual sign-out", () => {
    const { result } = renderAuth({ as: bob });

    act(() => {
      result.current.signOut();
    });
    act(() => {
      result.current.signOut("expired");
    });

    expect(result.current.signOutReason).toBeNull();
    expect(result.current.signedOutByUser).toBe(true);
  });
});

describe("a 401 from the API", () => {
  it("signs the current user out with the reason expired", async () => {
    const session = storeSessionFor(alice);
    server.use(http.get("/api/requests", () => unauthorized()));
    const { result } = renderAuth();

    await act(async () => {
      await expect(
        apiFetch("/api/requests", { token: session.token }),
      ).rejects.toMatchObject({ status: 401 });
    });

    expect(result.current.session).toBeNull();
    expect(result.current.signOutReason).toBe("expired");
    expect(result.current.signedOutByUser).toBe(false);
    expect(storedSession()).toBeNull();
  });

  it("is ignored when it answers the previous user's token", async () => {
    const bobSession = storeSessionFor(bob);
    server.use(http.get("/api/requests", () => unauthorized()));
    const { result } = renderAuth();
    act(() => {
      result.current.signOut();
    });
    await act(async () => {
      await result.current.signInDemo("alice");
    });

    // Bob's request was still on its way when Alice signed in.
    await act(async () => {
      await expect(
        apiFetch("/api/requests", { token: bobSession.token }),
      ).rejects.toMatchObject({ status: 401 });
    });

    expect(result.current.session?.sub).toBe("u-alice");
    expect(result.current.signOutReason).toBeNull();
    expect(storedSession()).toBe(JSON.stringify(result.current.session));
  });

  it("is ignored after the provider is gone", async () => {
    const session = storeSessionFor(alice);
    server.use(http.get("/api/requests", () => unauthorized()));
    const { unmount } = renderAuth();
    unmount();

    await expect(
      apiFetch("/api/requests", { token: session.token }),
    ).rejects.toMatchObject({ status: 401 });

    expect(storedSession()).toBe(JSON.stringify(session));
  });
});

describe("the React Query cache", () => {
  it("is cleared on sign-out, and running queries are cancelled", async () => {
    const { result, queryClient } = renderAuth({ as: bob });
    queryClient.setQueryData(["requests"], ["Bob's request"]);
    let aborted = false;
    const outcome = queryClient
      .query({
        queryKey: ["slow"],
        queryFn: ({ signal }) =>
          new Promise<never>((_resolve, reject) => {
            signal.addEventListener("abort", () => {
              aborted = true;
              reject(new Error("aborted"));
            });
          }),
      })
      .catch((error: unknown) => error);

    act(() => {
      result.current.signOut();
    });

    expect(await outcome).toBeInstanceOf(CancelledError);
    expect(aborted).toBe(true);
    expect(queryClient.getQueryData(["requests"])).toBeUndefined();
    expect(queryClient.getQueryCache().getAll()).toEqual([]);
  });

  it("is cleared on sign-in, so data never crosses users", async () => {
    const { result, queryClient } = renderAuth();
    queryClient.setQueryData(["requests"], ["left over"]);

    await act(async () => {
      await result.current.signInDemo("alice");
    });

    expect(queryClient.getQueryData(["requests"])).toBeUndefined();
  });
});
