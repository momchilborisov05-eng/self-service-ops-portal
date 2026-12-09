import { screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { describe, expect, it, vi } from "vitest";

import { SESSION_KEY } from "../auth/session";
import { alice, bob, carol } from "../test/fixtures";
import { renderApp, renderWithProviders } from "../test/render";
import { Layout } from "./Layout";

function navLinkNames(): (string | null)[] {
  const nav = screen.getByRole("navigation", { name: "Main" });
  return within(nav)
    .getAllByRole("link")
    .map((link) => link.textContent);
}

describe("the layout's landmarks", () => {
  it("has a banner, a main navigation, a main area and a footer", async () => {
    renderApp({ route: "/catalog", as: alice });

    await screen.findByRole("heading", { level: 1, name: "Catalog" });

    const banner = screen.getByRole("banner");
    expect(
      within(banner).getByRole("link", { name: "Northwind Ops Portal" }),
    ).toHaveAttribute("href", "/catalog");
    expect(within(banner).getByText("Demo")).toBeInTheDocument();
    expect(
      within(banner).getByRole("navigation", { name: "Main" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("main")).toHaveAttribute("id", "main");
    expect(screen.getByRole("contentinfo")).toHaveTextContent(
      "Demo company. Jira and Rundeck are simulated locally.",
    );
  });

  it("offers a skip link to the main area as the first Tab stop", async () => {
    const { user } = renderApp({ route: "/catalog", as: alice });
    await screen.findByRole("heading", { level: 1, name: "Catalog" });

    await user.tab();

    const skipLink = screen.getByRole("link", { name: "Skip to content" });
    expect(skipLink).toHaveFocus();
    expect(skipLink).toHaveAttribute("href", "#main");
  });

  it("shows no navigation, user or sign-out to a signed-out visitor", async () => {
    renderApp({ route: "/signin" });

    await screen.findByRole("button", { name: /Alice Petrova/ });

    const banner = screen.getByRole("banner");
    expect(within(banner).queryByRole("navigation")).not.toBeInTheDocument();
    expect(
      within(banner).queryByRole("button", { name: "Sign out" }),
    ).not.toBeInTheDocument();
    expect(
      within(banner).getByRole("button", { name: "Switch to dark theme" }),
    ).toBeInTheDocument();
  });
});

describe("the main navigation", () => {
  it.each([
    [alice, ["Catalog", "My requests"], "Requester"],
    [bob, ["Catalog", "My requests", "Approvals"], "Approver"],
    [carol, ["Catalog", "My requests", "Audit log"], "Admin"],
  ])(
    "shows $name the links and the role badge of that role",
    async (who, links, badge) => {
      renderApp({ route: "/catalog", as: who });

      await screen.findByRole("heading", { level: 1, name: "Catalog" });

      expect(navLinkNames()).toEqual(links);
      const banner = screen.getByRole("banner");
      expect(within(banner).getByText(who.name)).toBeInTheDocument();
      expect(within(banner).getByText(badge)).toBeInTheDocument();
    },
  );

  it("marks the link of the current page, and only that one", async () => {
    renderApp({ route: "/requests", as: bob });

    await screen.findByRole("heading", { level: 1, name: "My requests" });

    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "My requests" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(
      within(nav).getByRole("link", { name: "Catalog" }),
    ).not.toHaveAttribute("aria-current");
    expect(
      within(nav).getByRole("link", { name: "Approvals" }),
    ).not.toHaveAttribute("aria-current");
  });

  it("keeps My requests marked on a request's own page", async () => {
    renderApp({ route: "/requests/r-1", as: alice });

    await screen.findByRole("heading", { level: 1, name: "Request" });

    expect(screen.getByRole("link", { name: "My requests" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });
});

describe("moving between pages", () => {
  it("moves focus to the main area after a click on a nav link", async () => {
    const { user, location } = renderApp({ route: "/catalog", as: alice });
    await screen.findByRole("heading", { level: 1, name: "Catalog" });

    await user.click(screen.getByRole("link", { name: "My requests" }));

    await screen.findByRole("heading", { level: 1, name: "My requests" });
    expect(location()).toBe("/requests");
    await waitFor(() => {
      expect(screen.getByRole("main")).toHaveFocus();
    });
  });

  it("moves focus to the main area after Enter on a nav link", async () => {
    const { user } = renderApp({ route: "/catalog", as: bob });
    await screen.findByRole("heading", { level: 1, name: "Catalog" });

    screen.getByRole("link", { name: "Approvals" }).focus();
    await user.keyboard("{Enter}");

    await screen.findByRole("heading", { level: 1, name: "Approvals" });
    await waitFor(() => {
      expect(screen.getByRole("main")).toHaveFocus();
    });
  });

  it("leaves focus alone on the first page, also after a redirect", async () => {
    const { location } = renderApp({ route: "/", as: alice });

    await screen.findByRole("heading", { level: 1, name: "Catalog" });

    expect(location()).toBe("/catalog");
    expect(screen.getByRole("main")).not.toHaveFocus();
    expect(document.body).toHaveFocus();
  });

  it("names the page in the document title", async () => {
    const { user } = renderApp({ route: "/catalog", as: carol });
    await screen.findByRole("heading", { level: 1, name: "Catalog" });
    expect(document.title).toBe("Catalog · Northwind Ops Portal");

    await user.click(screen.getByRole("link", { name: "Audit log" }));

    await screen.findByRole("heading", { level: 1, name: "Audit log" });
    expect(document.title).toBe("Audit log · Northwind Ops Portal");
  });
});

describe("signing out from the top bar", () => {
  it("clears the session and shows the sign-in page without a message", async () => {
    const { user, location } = renderApp({ route: "/requests", as: bob });

    await user.click(await screen.findByRole("button", { name: "Sign out" }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/signin");
    expect(window.sessionStorage.getItem(SESSION_KEY)).toBeNull();
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(
      within(screen.getByRole("banner")).queryByText("Bob Ivanov"),
    ).not.toBeInTheDocument();
  });
});

describe("a page that throws", () => {
  function Broken(): never {
    throw new Error("This page is broken.");
  }

  it("leaves the layout usable, and the next page opens normally", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { user } = renderWithProviders(
      <Routes>
        <Route element={<Layout />}>
          <Route path="/broken" element={<Broken />} />
          <Route path="/catalog" element={<h1>Catalog</h1>} />
        </Route>
      </Routes>,
      { route: "/broken", as: alice },
    );

    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "Something went wrong",
      }),
    ).toBeInTheDocument();
    expect(
      within(screen.getByRole("main")).getByRole("alert"),
    ).toHaveTextContent("This page could not be shown.");

    await user.click(screen.getByRole("link", { name: "Catalog" }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
