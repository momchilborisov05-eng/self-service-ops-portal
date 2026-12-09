import { act, screen, waitFor, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { PortalEvent, PortalRequest } from "../api/types";
import { alice, bob, carol, portalEvent, portalRequest } from "../test/fixtures";
import { renderApp } from "../test/render";
import { apiError, server } from "../test/server";

const TITLE = "Access request: billing-db (read)";

const events: PortalEvent[] = [
  portalEvent(),
  portalEvent({
    seq: 2,
    at: "2026-12-09T10:00:01Z",
    action: "sent_for_approval",
    from: "submitted",
    to: "pending_approval",
  }),
];

interface Api {
  /** What the next GET answers. A test may replace it. */
  request: PortalRequest;
  gets: number;
  posts: { path: string; body: string }[];
}

/**
 * A small API for one request: GET answers its current state, a POST to
 * /cancel answers `onCancel()` or, without it, cancels the request.
 */
function requestApi(
  request: PortalRequest,
  onCancel?: (api: Api) => Response,
): Api {
  const api: Api = { request, gets: 0, posts: [] };
  server.use(
    http.get("/api/requests/:id", () => {
      api.gets += 1;
      return HttpResponse.json({ request: api.request, events });
    }),
    http.post("/api/requests/:id/cancel", async ({ request: post }) => {
      api.posts.push({
        path: new URL(post.url).pathname,
        body: await post.text(),
      });
      if (onCancel) {
        return onCancel(api);
      }
      api.request = { ...api.request, status: "cancelled" };
      return HttpResponse.json(api.request);
    }),
  );
  return api;
}

/** The text next to a term of a description list. */
function valueOf(term: string): string {
  const value = screen.getByText(term, { selector: "dt" }).nextElementSibling;
  if (value?.tagName !== "DD") {
    throw new Error(`"${term}" has no value next to it.`);
  }
  return value.textContent;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

async function findTitle(title = TITLE): Promise<HTMLElement> {
  // The first render of a file is slow on a busy machine.
  return screen.findByRole(
    "heading",
    { level: 1, name: title },
    { timeout: 4000 },
  );
}

describe("the request page", () => {
  it("shows the title, the status, the fields, the Jira key and the timeline", async () => {
    requestApi(
      portalRequest({ jira: { key: "NW-3", pending: false } }),
    );
    renderApp({ route: "/requests/r-1", as: alice });

    const heading = await findTitle();
    expect(document.title).toBe(`${TITLE} · Northwind Ops Portal`);
    const chip = screen.getByText("Pending approval");
    expect(chip).toHaveClass("chip-warning");
    expect(heading.parentElement).toContainElement(chip);

    // The labels come from the catalog, which is a request of its own.
    await screen.findByText("Application", { selector: "dt" });
    expect(valueOf("Application")).toBe("billing-db");
    expect(valueOf("Role")).toBe("read");
    expect(valueOf("Justification")).toBe("Quarterly audit of invoices");
    expect(valueOf("Duration")).toBe("30 days");
    expect(valueOf("Jira")).toBe("NW-3");
    expect(valueOf("Rundeck")).toBe("Not started");

    const timeline = screen.getByRole("list", { name: "Timeline" });
    const items = within(timeline).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[1]).toHaveTextContent("Sent for approval");
    expect(items[1]).toHaveTextContent("submitted -> pending_approval");
    expect(items[1]?.textContent).toMatch(
      /UTC.*Sent for approval.*submitted -> pending_approval/,
    );
    expect(items[0]).toHaveTextContent("Alice Petrova");
  });

  it("says who asked and when", async () => {
    requestApi(portalRequest());
    renderApp({ route: "/requests/r-1", as: bob });

    await findTitle();
    const lead = screen.getByText(/^Requested by Alice Petrova on/);
    expect(within(lead).getByText("9 Dec 2026, 10:00 UTC")).toHaveAttribute(
      "datetime",
      "2026-12-09T10:00:00Z",
    );
  });

  it.each([
    [{ key: "", pending: true }, "Jira ticket pending"],
    [{ key: "", pending: false }, "No Jira ticket"],
    [{ key: "NW-7", pending: true }, "NW-7"],
  ])("shows the Jira state %j as %s", async (jira, text) => {
    requestApi(portalRequest({ jira }));
    renderApp({ route: "/requests/r-1", as: alice });

    await findTitle();
    expect(valueOf("Jira")).toBe(text);
  });

  it.each([
    [{ executionId: "42", status: "running" }, "Execution 42 (running)"],
    [{ executionId: "42", status: "" }, "Execution 42"],
    [{ executionId: "", status: "" }, "Not started"],
  ])("shows the Rundeck state %j as %s", async (rundeck, text) => {
    requestApi(portalRequest({ status: "succeeded", rundeck }));
    renderApp({ route: "/requests/r-1", as: alice });

    await findTitle();
    expect(valueOf("Rundeck")).toBe(text);
  });

  it("names the fields of an item the catalog does not have by their raw names", async () => {
    requestApi(
      portalRequest({
        catalogItemId: "retired-item",
        fields: { cluster: "eu-1", nodes: 3, dry_run: true },
      }),
    );
    renderApp({ route: "/requests/r-1", as: alice });

    await findTitle();
    expect(valueOf("cluster")).toBe("eu-1");
    expect(valueOf("nodes")).toBe("3");
    expect(valueOf("dry_run")).toBe("true");
  });

  it("shows a field the catalog item does not list, after the ones it lists", async () => {
    requestApi(
      portalRequest({
        fields: { extra: "kept", role: "read", application: "billing-db" },
      }),
    );
    renderApp({ route: "/requests/r-1", as: alice });

    await findTitle();
    await waitFor(() => {
      expect(valueOf("Application")).toBe("billing-db");
    });
    expect(
      Array.from(document.querySelectorAll(".detail-fields dt")).map(
        (term) => term.textContent,
      ),
    ).toEqual(["Application", "Role", "extra"]);
  });

  it("shows an unknown status as its raw text", async () => {
    requestApi({ ...portalRequest(), status: "on_hold" as never });
    renderApp({ route: "/requests/r-1", as: alice });

    await findTitle();
    expect(screen.getByText("on_hold")).toHaveClass("chip-neutral");
  });
});

describe("the request page while it loads or fails", () => {
  it("says that it is loading under the heading Request", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("/api/requests/:id", async () => {
        await gate;
        return HttpResponse.json({ request: portalRequest(), events });
      }),
    );
    renderApp({ route: "/requests/r-1", as: alice });

    expect(
      await screen.findByRole("heading", { level: 1, name: "Request" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(
      "Loading the request...",
    );
    expect(document.title).toBe("Request · Northwind Ops Portal");

    release();

    await findTitle();
    expect(screen.queryByText("Loading the request...")).not.toBeInTheDocument();
  });

  it("says that a request was not found and links back to the list", async () => {
    renderApp({ route: "/requests/r-404", as: alice });

    expect(await screen.findByText("Request not found.")).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: "Request" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Back to my requests" }),
    ).toHaveAttribute("href", "/requests");
    expect(document.title).toBe("Request · Northwind Ops Portal");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("shows any other error with Try again", async () => {
    server.use(
      http.get("/api/requests/:id", () =>
        apiError(500, "internal", "Something broke on the server."),
      ),
    );
    const { user } = renderApp({ route: "/requests/r-1", as: alice });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Something broke on the server.");
    expect(
      screen.getByRole("heading", { level: 1, name: "Request" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Request not found.")).not.toBeInTheDocument();

    requestApi(portalRequest());
    await user.click(within(alert).getByRole("button", { name: "Try again" }));

    await findTitle();
  });

  it("asks for the request by the id in the address, encoded", async () => {
    const seen: string[] = [];
    server.use(
      http.get("/api/requests/:id", ({ request }) => {
        seen.push(new URL(request.url).pathname);
        return HttpResponse.json({
          request: portalRequest({ id: "a b" }),
          events,
        });
      }),
    );
    renderApp({ route: "/requests/a%20b", as: alice });

    await findTitle();
    expect(seen).toEqual(["/api/requests/a%20b"]);
  });
});

describe("the request page while the request moves", () => {
  it("asks again until the request has succeeded, then stops", async () => {
    const api = requestApi(
      portalRequest({
        status: "running",
        rundeck: { executionId: "42", status: "running" },
      }),
    );
    renderApp({ route: "/requests/r-1", as: alice, pollMs: 20 });

    await findTitle();
    expect(screen.getByText("Running")).toHaveClass("chip-info");
    const getsWhileRunning = api.gets;

    api.request = {
      ...api.request,
      status: "succeeded",
      rundeck: { executionId: "42", status: "succeeded" },
    };

    expect(await screen.findByText("Succeeded")).toHaveClass("chip-success");
    expect(api.gets).toBeGreaterThan(getsWhileRunning);
    expect(valueOf("Rundeck")).toBe("Execution 42 (succeeded)");

    const getsAtTheEnd = api.gets;
    await act(() => sleep(100));
    expect(api.gets).toBe(getsAtTheEnd);
  });

  it("does not ask again for a request that waits for approval", async () => {
    const api = requestApi(portalRequest());
    renderApp({ route: "/requests/r-1", as: alice, pollMs: 20 });

    await findTitle();
    const getsAfterLoading = api.gets;
    await act(() => sleep(100));
    expect(api.gets).toBe(getsAfterLoading);
  });
});

describe("Cancel request", () => {
  const cancelButton = { name: "Cancel request" };

  it("posts to /cancel without a body and shows the request as cancelled", async () => {
    const api = requestApi(portalRequest());
    const { user } = renderApp({ route: "/requests/r-1", as: alice });
    await findTitle();

    await user.click(screen.getByRole("button", cancelButton));

    expect(await screen.findByText("Cancelled")).toHaveClass("chip-neutral");
    expect(api.posts).toEqual([{ path: "/api/requests/r-1/cancel", body: "" }]);
    expect(screen.queryByRole("button", cancelButton)).not.toBeInTheDocument();
    expect(screen.queryByText("Pending approval")).not.toBeInTheDocument();
  });

  it.each(["submitted", "pending_approval", "approved"] as const)(
    "is offered to the requester while the request is %s",
    async (status) => {
      requestApi(portalRequest({ status }));
      renderApp({ route: "/requests/r-1", as: alice });

      await findTitle();
      expect(screen.getByRole("button", cancelButton)).toBeEnabled();
    },
  );

  it.each(["running", "succeeded", "failed", "rejected", "cancelled"] as const)(
    "is not offered while the request is %s",
    async (status) => {
      requestApi(portalRequest({ status }));
      renderApp({ route: "/requests/r-1", as: alice });

      await findTitle();
      expect(
        screen.queryByRole("button", cancelButton),
      ).not.toBeInTheDocument();
    },
  );

  it("is not offered to Bob, an approver who did not make the request", async () => {
    requestApi(portalRequest());
    renderApp({ route: "/requests/r-1", as: bob });

    await findTitle();
    expect(screen.queryByRole("button", cancelButton)).not.toBeInTheDocument();
  });

  it("lets Carol, an admin, cancel Alice's request", async () => {
    const api = requestApi(portalRequest());
    const { user } = renderApp({ route: "/requests/r-1", as: carol });
    await findTitle();

    await user.click(screen.getByRole("button", cancelButton));

    expect(await screen.findByText("Cancelled")).toBeInTheDocument();
    expect(api.posts).toHaveLength(1);
  });

  it("is disabled while the cancel is on its way, so a second click sends nothing", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const api = requestApi(portalRequest());
    server.use(
      http.post("/api/requests/:id/cancel", async () => {
        api.posts.push({ path: "gated", body: "" });
        await gate;
        api.request = { ...api.request, status: "cancelled" };
        return HttpResponse.json(api.request);
      }),
    );
    const { user } = renderApp({ route: "/requests/r-1", as: alice });
    await findTitle();
    const button = screen.getByRole("button", cancelButton);

    await user.click(button);
    await waitFor(() => {
      expect(button).toBeDisabled();
    });
    await user.click(button);
    release();

    expect(await screen.findByText("Cancelled")).toBeInTheDocument();
    expect(api.posts).toHaveLength(1);
  });

  it("says that the request changed after a 409 and shows its current state", async () => {
    const api = requestApi(portalRequest(), (current) => {
      // Somebody approved it and the run started in the meantime.
      current.request = { ...current.request, status: "running" };
      return apiError(409, "conflict", "The request cannot be cancelled now.");
    });
    const { user } = renderApp({ route: "/requests/r-1", as: alice });
    await findTitle();
    const getsBefore = api.gets;

    await user.click(screen.getByRole("button", cancelButton));

    expect(
      await screen.findByText(
        "This request changed before your action. The page now shows its current state.",
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText("Running")).toBeInTheDocument();
    expect(api.gets).toBeGreaterThan(getsBefore);
    expect(screen.queryByRole("button", cancelButton)).not.toBeInTheDocument();
    expect(
      screen.queryByText("The request cannot be cancelled now."),
    ).not.toBeInTheDocument();
  });

  it("shows the API's message after any other failure and can be tried again", async () => {
    const api = requestApi(portalRequest(), () =>
      apiError(403, "forbidden", "Only the requester or an admin can cancel."),
    );
    const { user } = renderApp({ route: "/requests/r-1", as: alice });
    await findTitle();

    await user.click(screen.getByRole("button", cancelButton));

    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Only the requester or an admin can cancel.",
    );
    expect(screen.getByText("Pending approval")).toBeInTheDocument();
    expect(screen.getByRole("button", cancelButton)).toBeEnabled();
    expect(api.posts).toHaveLength(1);
  });
});
