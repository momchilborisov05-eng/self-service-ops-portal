import { act, screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";

import { apiFetch } from "../api/client";
import { alice } from "../test/fixtures";
import { renderApp, storeSessionFor } from "../test/render";
import { server, unauthorized } from "../test/server";

// Review Focus 2: the demo token lasts one hour. When it expires in the middle
// of a session, the next API call must lead to the sign-in page with a clear
// message, not to a broken page.
describe("a token that expires in the middle of a session", () => {
  it("sends Alice to /signin with a clear message and forgets the session", async () => {
    const session = storeSessionFor(alice);
    server.use(http.get("/api/requests", () => unauthorized()));
    const { location } = renderApp({ route: "/requests" });
    expect(
      await screen.findByRole("heading", { level: 1, name: "My requests" }),
    ).toBeInTheDocument();

    // /requests is a placeholder in this task, so the test makes the request
    // the page will make. Task 15 replaces this with the page's own request.
    await act(async () => {
      await expect(
        apiFetch("/api/requests?mine=true", { token: session.token }),
      ).rejects.toMatchObject({ status: 401, code: "unauthorized" });
    });

    expect(
      await screen.findByText("Your session expired. Sign in again."),
    ).toBeInTheDocument();
    expect(location()).toBe("/signin");
    expect(window.sessionStorage.getItem("ops-session")).toBeNull();
    expect(
      screen.queryByRole("heading", { level: 1, name: "My requests" }),
    ).not.toBeInTheDocument();
    await screen.findByRole("button", { name: /Alice Petrova/ });
  });
});
