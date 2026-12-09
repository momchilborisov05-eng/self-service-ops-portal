import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";

import { alice, bob, secondsFromNow, tokenFor } from "../test/fixtures";
import { renderApp, storeSessionFor } from "../test/render";
import { server } from "../test/server";

const EXPIRED_MESSAGE = "Your session expired. Sign in again.";

describe("the sign-in page in demo mode", () => {
  it("shows Alice, Bob and Carol from /idp/users, each with a role", async () => {
    renderApp({ route: "/signin" });

    const aliceButton = await screen.findByRole("button", {
      name: /Alice Petrova/,
    });
    const bobButton = screen.getByRole("button", { name: /Bob Ivanov/ });
    const carolButton = screen.getByRole("button", { name: /Carol Dimitrova/ });

    expect(within(aliceButton).getByText("Requester")).toBeInTheDocument();
    expect(within(bobButton).getByText("Approver")).toBeInTheDocument();
    expect(within(carolButton).getByText("Admin")).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: "Sign in" }),
    ).toBeInTheDocument();
  });

  it("signs Bob in: posts username=bob as a form, lands on /catalog, shows his name and the Approvals link", async () => {
    const tokenRequests: { contentType: string | null; body: string }[] = [];
    server.use(
      http.post("/idp/token", async ({ request }) => {
        tokenRequests.push({
          contentType: request.headers.get("content-type"),
          body: await request.text(),
        });
        return HttpResponse.json({
          access_token: tokenFor(bob),
          token_type: "Bearer",
          expires_in: 3600,
        });
      }),
    );
    const { user, location } = renderApp({ route: "/signin" });

    await user.click(await screen.findByRole("button", { name: /Bob Ivanov/ }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/catalog");
    const banner = screen.getByRole("banner");
    expect(within(banner).getByText("Bob Ivanov")).toBeInTheDocument();
    expect(
      within(banner).getByRole("link", { name: "Approvals" }),
    ).toBeInTheDocument();
    expect(tokenRequests).toHaveLength(1);
    expect(tokenRequests[0]?.body).toBe("username=bob");
    expect(tokenRequests[0]?.contentType).toMatch(
      /^application\/x-www-form-urlencoded/,
    );
  });

  it("signs Alice in without an Approvals link", async () => {
    const { user } = renderApp({ route: "/signin" });

    await user.click(
      await screen.findByRole("button", { name: /Alice Petrova/ }),
    );

    await screen.findByRole("heading", { level: 1, name: "Catalog" });
    const banner = screen.getByRole("banner");
    expect(within(banner).getByText("Alice Petrova")).toBeInTheDocument();
    expect(
      within(banner).queryByRole("link", { name: "Approvals" }),
    ).not.toBeInTheDocument();
    expect(
      within(banner).queryByRole("link", { name: "Audit log" }),
    ).not.toBeInTheDocument();
  });

  it("shows an error with the dev stack hint and a Retry button when the users cannot be loaded", async () => {
    server.use(http.get("/idp/users", () => HttpResponse.error()));
    const { user } = renderApp({ route: "/signin" });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Could not load the demo users.");
    expect(alert).toHaveTextContent("go run ./cmd/devstack");

    server.resetHandlers();
    await user.click(screen.getByRole("button", { name: "Retry" }));

    expect(
      await screen.findByRole("button", { name: /Alice Petrova/ }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("shows a message and stays on the page when the token request fails", async () => {
    server.use(
      http.post("/idp/token", () =>
        HttpResponse.json({ error: "invalid_request" }, { status: 400 }),
      ),
    );
    const { user, location } = renderApp({ route: "/signin" });

    await user.click(await screen.findByRole("button", { name: /Bob Ivanov/ }));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not sign in. Try again.",
    );
    expect(location()).toBe("/signin");
    expect(screen.getByRole("button", { name: /Bob Ivanov/ })).toBeEnabled();
    expect(window.sessionStorage.getItem("ops-session")).toBeNull();
  });

  it("shows the expired-session message in a live region after an expired stored session", async () => {
    storeSessionFor(alice, { exp: secondsFromNow(-60) });
    const { location } = renderApp({ route: "/catalog" });

    const message = await screen.findByText(EXPIRED_MESSAGE);

    expect(message.closest('[role="status"]')).toBeInTheDocument();
    expect(location()).toBe("/signin");
    await screen.findByRole("button", { name: /Alice Petrova/ });
  });

  it("shows no expired-session message on a first visit", async () => {
    renderApp({ route: "/signin" });

    await screen.findByRole("button", { name: /Alice Petrova/ });

    expect(screen.queryByText(EXPIRED_MESSAGE)).not.toBeInTheDocument();
  });
});

describe("where a sign-in lands", () => {
  it("goes back to the page a signed-out visitor asked for, kept out of the URL", async () => {
    const { user, location } = renderApp({ route: "/requests?mine=true" });

    const aliceButton = await screen.findByRole("button", {
      name: /Alice Petrova/,
    });
    expect(location()).toBe("/signin");

    await user.click(aliceButton);

    expect(
      await screen.findByRole("heading", { level: 1, name: "My requests" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/requests?mine=true");
  });

  it("lands on /catalog when Bob signs out and Alice signs in", async () => {
    const { user, location } = renderApp({ route: "/requests", as: bob });

    await user.click(await screen.findByRole("button", { name: "Sign out" }));
    await user.click(
      await screen.findByRole("button", { name: /Alice Petrova/ }),
    );

    expect(
      await screen.findByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/catalog");
    expect(
      within(screen.getByRole("banner")).getByText("Alice Petrova"),
    ).toBeInTheDocument();
  });

  it("redirects /signin to /catalog when a session exists", async () => {
    const { location } = renderApp({ route: "/signin", as: alice });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/catalog");
  });
});

describe("the sign-in page in OIDC mode", () => {
  it("says what is missing when the authority and the client id are not set", async () => {
    vi.stubEnv("VITE_AUTH_MODE", "oidc");
    renderApp({ route: "/signin" });

    const alert = await screen.findByRole("alert");

    expect(alert).toHaveTextContent("VITE_OIDC_AUTHORITY");
    expect(alert).toHaveTextContent("VITE_OIDC_CLIENT_ID");
    expect(screen.queryByRole("button", { name: /Alice Petrova/ })).toBeNull();
  });

  it("shows one sign-in button and no demo users when it is set up", async () => {
    vi.stubEnv("VITE_AUTH_MODE", "oidc");
    vi.stubEnv("VITE_OIDC_AUTHORITY", "https://idp.example");
    vi.stubEnv("VITE_OIDC_CLIENT_ID", "ops-portal");
    renderApp({ route: "/signin" });

    expect(
      await screen.findByRole("button", { name: "Sign in with your account" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Alice Petrova/ })).toBeNull();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
