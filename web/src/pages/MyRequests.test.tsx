import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { PortalRequest } from "../api/types";
import { alice, bob, carol, portalRequest } from "../test/fixtures";
import { renderWithProviders } from "../test/render";
import { apiError, server } from "../test/server";
import { MyRequests } from "./MyRequests";

const mine = [
  portalRequest(),
  portalRequest({
    id: "r-2",
    title: "Restart checkout-api in staging",
    status: "succeeded",
    createdAt: "2026-12-08T08:30:00Z",
  }),
];

const bobs = portalRequest({
  id: "r-9",
  title: "Rotate the secret of billing-api",
  requester: { sub: bob.sub, name: bob.name },
  status: "running",
});

/**
 * Answers GET /api/requests: `own` with mine=true, `everyone` without it.
 * Returns the paths and queries it was asked for.
 */
function requestsApi(
  own: PortalRequest[],
  everyone: PortalRequest[] = [],
): string[] {
  const seen: string[] = [];
  server.use(
    http.get("/api/requests", ({ request }) => {
      const url = new URL(request.url);
      seen.push(url.pathname + url.search);
      return HttpResponse.json({
        items: url.searchParams.get("mine") === "true" ? own : everyone,
      });
    }),
  );
  return seen;
}

function rowOf(title: string): HTMLElement {
  const row = screen.getByRole("link", { name: title }).closest("tr");
  if (!row) {
    throw new Error(`No row for "${title}".`);
  }
  return row;
}

describe("the My requests page", () => {
  it("shows each request with its title as a link, its status and when it was created", async () => {
    const seen = requestsApi(mine);
    renderWithProviders(<MyRequests />, { as: alice });

    const table = await screen.findByRole("table", { name: "Your requests" });
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((header) => header.textContent),
    ).toEqual(["Title", "Status", "Created"]);

    const first = rowOf("Access request: billing-db (read)");
    expect(
      within(first).getByRole("link", {
        name: "Access request: billing-db (read)",
      }),
    ).toHaveAttribute("href", "/requests/r-1");
    expect(within(first).getByText("Pending approval")).toHaveClass(
      "chip-warning",
    );
    const created = within(first).getByText("9 Dec 2026, 10:00 UTC");
    expect(created.tagName).toBe("TIME");
    expect(created).toHaveAttribute("datetime", "2026-12-09T10:00:00Z");

    const second = rowOf("Restart checkout-api in staging");
    expect(within(second).getByText("Succeeded")).toBeInTheDocument();
    expect(
      within(second).getByText("8 Dec 2026, 08:30 UTC"),
    ).toBeInTheDocument();
    expect(seen).toEqual(["/api/requests?mine=true"]);
  });

  it("has the heading and the page title Task 13 gave it", async () => {
    requestsApi(mine);
    renderWithProviders(<MyRequests />, { as: alice });

    expect(
      screen.getByRole("heading", { level: 1, name: "My requests" }),
    ).toBeInTheDocument();
    expect(document.title).toBe("My requests · Northwind Ops Portal");
    await screen.findByRole("table");
  });

  it("puts the table in a region that scrolls sideways and can take focus", async () => {
    requestsApi(mine);
    renderWithProviders(<MyRequests />, { as: alice });

    const table = await screen.findByRole("table");
    const region = screen.getByRole("region", { name: "My requests" });
    expect(region).toContainElement(table);
    expect(region).toHaveClass("table-scroll");
    expect(region).toHaveAttribute("tabindex", "0");
    expect(table).toHaveClass("data-table");
  });

  it("says so when there are no requests", async () => {
    requestsApi([]);
    renderWithProviders(<MyRequests />, { as: alice });

    expect(await screen.findByText("No requests yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("says that it is loading, in a status region", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("/api/requests", async () => {
        await gate;
        return HttpResponse.json({ items: mine });
      }),
    );
    renderWithProviders(<MyRequests />, { as: alice });

    expect(screen.getByRole("status")).toHaveTextContent(
      "Loading requests...",
    );

    release();

    await screen.findByRole("table");
    expect(screen.queryByText("Loading requests...")).not.toBeInTheDocument();
  });

  it("shows the error with Try again, and loads the list on Try again", async () => {
    server.use(
      http.get("/api/requests", () =>
        apiError(500, "internal", "Something broke on the server."),
      ),
    );
    const { user } = renderWithProviders(<MyRequests />, { as: alice });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Something broke on the server.");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();

    requestsApi(mine);
    await user.click(within(alert).getByRole("button", { name: "Try again" }));

    expect(await screen.findByRole("table")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("the All requests toggle", () => {
  it.each([
    ["Alice", alice],
    ["Bob, an approver", bob],
  ])("is not there for %s", async (_name, user) => {
    const seen = requestsApi(mine, [...mine, bobs]);
    renderWithProviders(<MyRequests />, { as: user });

    await screen.findByRole("table");
    expect(
      screen.queryByRole("button", { name: "All requests" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("columnheader", { name: "Requester" }),
    ).not.toBeInTheDocument();
    expect(seen).toEqual(["/api/requests?mine=true"]);
  });

  it("lets Carol, an admin, switch to every request and back", async () => {
    const seen = requestsApi([], [...mine, bobs]);
    const { user } = renderWithProviders(<MyRequests />, { as: carol });

    const toggle = screen.getByRole("button", { name: "All requests" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(await screen.findByText("No requests yet.")).toBeInTheDocument();
    expect(seen).toEqual(["/api/requests?mine=true"]);

    await user.click(toggle);

    const table = await screen.findByRole("table", { name: "All requests" });
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(seen).toEqual(["/api/requests?mine=true", "/api/requests"]);
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((header) => header.textContent),
    ).toEqual(["Title", "Requester", "Status", "Created"]);
    expect(within(table).getAllByRole("row")).toHaveLength(4);
    expect(
      within(rowOf("Rotate the secret of billing-api")).getByText("Bob Ivanov"),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: "My requests" }),
    ).toBeInTheDocument();

    await user.click(toggle);

    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByText("No requests yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });
});
