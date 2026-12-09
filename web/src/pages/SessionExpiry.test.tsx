import { screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";

import { alice } from "../test/fixtures";
import { renderApp, storeSessionFor } from "../test/render";
import { server, unauthorized } from "../test/server";

// Review Focus 2: the demo token lasts one hour. When it expires in the middle
// of a session, the next API call must lead to the sign-in page with a clear
// message, not to a broken page.
describe("a token that expires in the middle of a session", () => {
  it("sends Alice to /signin with a clear message and forgets the session", async () => {
    storeSessionFor(alice);
    const seen: string[] = [];
    server.use(
      http.get("/api/requests", ({ request }) => {
        const url = new URL(request.url);
        seen.push(url.pathname + url.search);
        return unauthorized();
      }),
    );
    // The My requests page asks for its list, and the API answers 401.
    const { location } = renderApp({ route: "/requests" });

    expect(
      await screen.findByText("Your session expired. Sign in again."),
    ).toBeInTheDocument();
    expect(location()).toBe("/signin");
    expect(window.sessionStorage.getItem("ops-session")).toBeNull();
    expect(
      screen.queryByRole("heading", { level: 1, name: "My requests" }),
    ).not.toBeInTheDocument();
    await screen.findByRole("button", { name: /Alice Petrova/ });
    expect(seen).toContain("/api/requests?mine=true");
  });
});
