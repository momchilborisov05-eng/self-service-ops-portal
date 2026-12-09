import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { alice, catalog } from "../test/fixtures";
import { renderWithProviders } from "../test/render";
import { apiError, server } from "../test/server";
import { Catalog } from "./Catalog";

function cardOf(title: string): HTMLElement {
  const card = screen
    .getByRole("heading", { level: 2, name: title })
    .closest("li");
  if (!card) {
    throw new Error(`No card for "${title}".`);
  }
  return card;
}

describe("the catalog page", () => {
  it("shows the heading, the page title and the suggestion box", async () => {
    renderWithProviders(<Catalog />, { as: alice });

    expect(
      screen.getByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(
      await screen.findByLabelText("Describe what you need"),
    ).toBeInTheDocument();
    expect(document.title).toBe("Catalog · Northwind Ops Portal");
  });

  it("renders the 4 catalog items as cards", async () => {
    renderWithProviders(<Catalog />, { as: alice });

    const list = await screen.findByRole("list", { name: "Catalog items" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(4);
    expect(
      within(list)
        .getAllByRole("heading", { level: 2 })
        .map((heading) => heading.textContent),
    ).toEqual([
      "Access request",
      "Restart a service",
      "Temporary dev environment",
      "Rotate a service secret",
    ]);
    expect(
      within(cardOf("Restart a service")).getByText(
        "Restart one of the platform services in staging or production.",
      ),
    ).toBeInTheDocument();
  });

  it("links Start on Restart a service to /new/restart-service", async () => {
    renderWithProviders(<Catalog />, { as: alice });
    await screen.findByRole("list", { name: "Catalog items" });

    const start = within(cardOf("Restart a service")).getByRole("link", {
      name: "Start: Restart a service",
    });

    expect(start).toHaveAttribute("href", "/new/restart-service");
    expect(start).toHaveTextContent(/^Start/);
  });

  it("gives every Start link its own name", async () => {
    renderWithProviders(<Catalog />, { as: alice });
    const list = await screen.findByRole("list", { name: "Catalog items" });

    const names = within(list)
      .getAllByRole("link")
      .map((link) => link.textContent);

    expect(names).toEqual(catalog.items.map((item) => `Start: ${item.title}`));
  });

  it.each([
    { title: "Access request", hint: "Always needs approval." },
    {
      title: "Restart a service",
      hint: "Needs approval unless Environment is staging.",
    },
    {
      title: "Temporary dev environment",
      hint: "Needs approval when Lifetime is above 24 hours.",
    },
  ])("says on the $title card: $hint", async ({ title, hint }) => {
    renderWithProviders(<Catalog />, { as: alice });
    await screen.findByRole("list", { name: "Catalog items" });

    expect(within(cardOf(title)).getByText(hint)).toBeInTheDocument();
  });

  it("shows busy skeleton cards while the catalog loads", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("/api/catalog", async () => {
        await gate;
        return HttpResponse.json(catalog);
      }),
    );
    renderWithProviders(<Catalog />, { as: alice });

    const loading = screen.getByText("Loading the catalog…");
    expect(loading.closest('[aria-busy="true"]')).not.toBeNull();
    expect(
      screen.getByRole("heading", { level: 1, name: "Catalog" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("list")).not.toBeInTheDocument();

    release();

    expect(
      await screen.findByRole("list", { name: "Catalog items" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Loading the catalog…")).not.toBeInTheDocument();
  });

  it("shows an error with Retry when the catalog cannot be loaded, and loads it on Retry", async () => {
    let calls = 0;
    server.use(
      http.get("/api/catalog", () => {
        calls += 1;
        return apiError(500, "internal", "Something broke.");
      }),
    );
    const { user } = renderWithProviders(<Catalog />, { as: alice });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Could not load the catalog.");
    expect(calls).toBe(3);
    expect(screen.queryByRole("list")).not.toBeInTheDocument();
    expect(
      screen.queryByLabelText("Describe what you need"),
    ).not.toBeInTheDocument();

    server.resetHandlers();
    await user.click(within(alert).getByRole("button", { name: "Retry" }));

    expect(
      await screen.findByRole("list", { name: "Catalog items" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says so when the catalog has no items", async () => {
    server.use(
      http.get("/api/catalog", () => HttpResponse.json({ items: [] })),
    );
    renderWithProviders(<Catalog />, { as: alice });

    expect(
      await screen.findByText("No catalog items yet."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("list")).not.toBeInTheDocument();
    expect(
      screen.queryByLabelText("Describe what you need"),
    ).not.toBeInTheDocument();
  });
});
