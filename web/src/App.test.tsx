import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { alice } from "./test/fixtures";
import { renderApp } from "./test/render";

describe("the route tree", () => {
  it("sends / to the catalog", async () => {
    const { location } = renderApp({ route: "/", as: alice });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/catalog");
  });

  it.each([
    ["/catalog", "Catalog"],
    ["/new/vm", "New request"],
    ["/requests", "My requests"],
    ["/requests/r-1", "Request"],
  ])("shows a signed-in user the page at %s", async (route, heading) => {
    const { location } = renderApp({ route, as: alice });

    expect(
      await screen.findByRole("heading", { level: 1, name: heading }),
    ).toBeInTheDocument();
    expect(location()).toBe(route);
  });

  it("says so when a signed-in user opens an address that does not exist", async () => {
    const { location } = renderApp({ route: "/nowhere", as: alice });

    expect(await screen.findByText("Page not found.")).toBeInTheDocument();
    expect(location()).toBe("/nowhere");
    expect(screen.getByRole("link", { name: "Go to the catalog" })).toHaveAttribute(
      "href",
      "/catalog",
    );
    expect(document.title).toBe("Page not found · Northwind Ops Portal");
  });

  it("asks a signed-out visitor to sign in before anything else, also at an unknown address", async () => {
    const { location } = renderApp({ route: "/nowhere" });

    await screen.findByRole("button", { name: /Alice Petrova/ });
    expect(location()).toBe("/signin");
  });

  it("sends /callback to the sign-in page in demo mode", async () => {
    const { location } = renderApp({ route: "/callback?code=abc&state=def" });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/signin");
  });
});
