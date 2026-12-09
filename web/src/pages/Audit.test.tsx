import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { PortalEvent } from "../api/types";
import { bob, carol, portalEvent } from "../test/fixtures";
import { renderWithProviders } from "../test/render";
import { apiError, server } from "../test/server";
import { Audit } from "./Audit";

const TITLE = "Access request: billing-db (read)";

const events: PortalEvent[] = [
  portalEvent({
    seq: 2,
    at: "2026-12-09T10:00:01Z",
    action: "sent_for_approval",
    from: "submitted",
    to: "pending_approval",
    requestTitle: TITLE,
  }),
  portalEvent({ requestTitle: TITLE }),
  portalEvent({
    requestId: "r-7",
    seq: 3,
    at: "2026-12-09T09:00:00Z",
    actor: { sub: bob.sub, name: bob.name },
    action: "rejected",
    from: "pending_approval",
    to: "rejected",
    comment: "Use staging first",
  }),
];

function auditApi(items: PortalEvent[]): string[] {
  const seen: string[] = [];
  server.use(
    http.get("/api/audit", ({ request }) => {
      const url = new URL(request.url);
      seen.push(url.pathname + url.search);
      return HttpResponse.json({ items });
    }),
  );
  return seen;
}

function cellsOf(row: HTMLElement | undefined): (string | null)[] {
  if (!row) {
    throw new Error("The row is missing.");
  }
  return within(row)
    .getAllByRole("cell")
    .map((cell) => cell.textContent);
}

describe("the Audit log page", () => {
  it("shows Carol the events in the order the API gave them", async () => {
    const seen = auditApi(events);
    renderWithProviders(<Audit />, { as: carol });

    expect(
      screen.getByRole("heading", { level: 1, name: "Audit log" }),
    ).toBeInTheDocument();
    expect(document.title).toBe("Audit log · Northwind Ops Portal");

    const table = await screen.findByRole("table", { name: "Audit events" });
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((header) => header.textContent),
    ).toEqual(["Time", "Actor", "Request", "Action", "Change"]);

    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);
    expect(cellsOf(rows[0])).toEqual([
      "9 Dec 2026, 10:00 UTC",
      "Alice Petrova",
      TITLE,
      "Sent for approval",
      "submitted -> pending_approval",
    ]);
    expect(cellsOf(rows[1])).toEqual([
      "9 Dec 2026, 10:00 UTC",
      "Alice Petrova",
      TITLE,
      "Submitted",
      "submitted",
    ]);
    expect(seen).toEqual(["/api/audit"]);
  });

  it("links each row to its request, and shows the id when the title is missing", async () => {
    auditApi(events);
    renderWithProviders(<Audit />, { as: carol });

    const table = await screen.findByRole("table");
    const rows = within(table).getAllByRole("row").slice(1);
    const [first, , third] = rows;
    if (!first || !third) {
      throw new Error("Rows are missing.");
    }
    expect(within(first).getByRole("link", { name: TITLE })).toHaveAttribute(
      "href",
      "/requests/r-1",
    );
    expect(within(third).getByRole("link", { name: "r-7" })).toHaveAttribute(
      "href",
      "/requests/r-7",
    );
    expect(cellsOf(third)).toEqual([
      "9 Dec 2026, 09:00 UTC",
      "Bob Ivanov",
      "r-7",
      "Rejected",
      "pending_approval -> rejected",
    ]);
  });

  it("marks the time up as a time element", async () => {
    auditApi([portalEvent()]);
    renderWithProviders(<Audit />, { as: carol });

    const time = await screen.findByText("9 Dec 2026, 10:00 UTC");
    expect(time.tagName).toBe("TIME");
    expect(time).toHaveAttribute("datetime", "2026-12-09T10:00:00Z");
  });

  it("shows an unknown action as its raw text", async () => {
    auditApi([portalEvent({ action: "escalated", from: "a", to: "b" })]);
    renderWithProviders(<Audit />, { as: carol });

    const table = await screen.findByRole("table");
    expect(cellsOf(within(table).getAllByRole("row")[1]).slice(3)).toEqual([
      "escalated",
      "a -> b",
    ]);
  });

  it("puts the table in a region that scrolls sideways and can take focus", async () => {
    auditApi(events);
    renderWithProviders(<Audit />, { as: carol });

    const table = await screen.findByRole("table");
    const region = screen.getByRole("region", { name: "Audit log" });
    expect(region).toContainElement(table);
    expect(region).toHaveClass("table-scroll");
    expect(region).toHaveAttribute("tabindex", "0");
    expect(table).toHaveClass("data-table");
  });

  it("says so when there are no events", async () => {
    auditApi([]);
    renderWithProviders(<Audit />, { as: carol });

    expect(await screen.findByText("No events yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("says that it is loading, in a status region", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("/api/audit", async () => {
        await gate;
        return HttpResponse.json({ items: events });
      }),
    );
    renderWithProviders(<Audit />, { as: carol });

    expect(screen.getByRole("status")).toHaveTextContent(
      "Loading the audit log...",
    );

    release();

    await screen.findByRole("table");
    expect(
      screen.queryByText("Loading the audit log..."),
    ).not.toBeInTheDocument();
  });

  it("shows the error with Try again, and loads the log on Try again", async () => {
    server.use(
      http.get("/api/audit", () =>
        apiError(403, "forbidden", "Only admins can read the audit log."),
      ),
    );
    const { user } = renderWithProviders(<Audit />, { as: carol });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Only admins can read the audit log.");

    auditApi(events);
    await user.click(within(alert).getByRole("button", { name: "Try again" }));

    expect(await screen.findByRole("table")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
