import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { alice, bob, carol } from "../test/fixtures";
import { renderApp } from "../test/render";

const NO_ACCESS = "You don't have access to this page.";

describe("role-gated routes", () => {
  it("tells Alice she has no access to /approvals, inside the layout", async () => {
    const { location } = renderApp({ route: "/approvals", as: alice });

    const main = await screen.findByRole("main");
    expect(await within(main).findByText(NO_ACCESS)).toBeInTheDocument();
    expect(location()).toBe("/approvals");
    expect(
      within(screen.getByRole("banner")).getByText("Alice Petrova"),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { level: 1, name: "Approvals" }),
    ).not.toBeInTheDocument();
  });

  it("sends a signed-out visit to /requests to the sign-in page", async () => {
    const { location } = renderApp({ route: "/requests" });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/signin");
    await screen.findByRole("button", { name: /Alice Petrova/ });
  });

  it.each(["/", "/catalog", "/new/vm", "/requests/r-1", "/approvals", "/audit"])(
    "sends a signed-out visit to %s to the sign-in page",
    async (route) => {
      const { location } = renderApp({ route });

      await screen.findByRole("button", { name: /Alice Petrova/ });
      expect(location()).toBe("/signin");
    },
  );

  it("lets Bob, an approver, open /approvals", async () => {
    renderApp({ route: "/approvals", as: bob });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Approvals" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(NO_ACCESS)).not.toBeInTheDocument();
  });

  it("keeps Carol, an admin who is not an approver, out of /approvals", async () => {
    renderApp({ route: "/approvals", as: carol });

    expect(await screen.findByText(NO_ACCESS)).toBeInTheDocument();
  });

  it("lets Carol, an admin, open /audit", async () => {
    renderApp({ route: "/audit", as: carol });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Audit log" }),
    ).toBeInTheDocument();
  });

  it("keeps Bob, who is not an admin, out of /audit", async () => {
    renderApp({ route: "/audit", as: bob });

    expect(await screen.findByText(NO_ACCESS)).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { level: 1, name: "Audit log" }),
    ).not.toBeInTheDocument();
  });
});
