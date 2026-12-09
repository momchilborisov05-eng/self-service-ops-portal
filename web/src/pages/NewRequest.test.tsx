import { screen, waitFor, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { alice, catalog, portalRequest } from "../test/fixtures";
import { renderApp } from "../test/render";
import { apiError, server, unauthorized } from "../test/server";

const UUID_V4 =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
const UNREACHABLE =
  "Couldn't reach the server. Try again; the same request is never created twice.";
const SERVER_FAILED =
  "Something went wrong on our side. Try again; the same request is never created twice.";

interface Post {
  key: string | null;
  body: unknown;
}

/**
 * Answers POST /api/requests: with each of `answers` in turn, then with a
 * created request. Returns the requests it got.
 */
function requestsApi(...answers: (() => Response)[]): Post[] {
  const posts: Post[] = [];
  server.use(
    http.post("/api/requests", async ({ request }) => {
      posts.push({
        key: request.headers.get("idempotency-key"),
        body: await request.json(),
      });
      const answer = answers[posts.length - 1];
      return answer
        ? answer()
        : HttpResponse.json(portalRequest(), { status: 201 });
    }),
  );
  return posts;
}

function openForm(itemId = "access-request") {
  return renderApp({ route: `/new/${itemId}`, as: alice });
}

async function fillAccessRequest(user: UserEvent): Promise<void> {
  await user.selectOptions(
    await screen.findByLabelText("Application"),
    "billing-db",
  );
  await user.selectOptions(screen.getByLabelText("Role"), "read");
  await user.type(
    screen.getByLabelText("Justification"),
    "Quarterly audit of invoices",
  );
  await user.type(screen.getByLabelText("Duration"), "30");
}

function submitButton(): HTMLElement {
  return screen.getByRole("button", { name: "Submit request" });
}

describe("the new request page", () => {
  it("shows the item's title, description, approval hint and form", async () => {
    openForm("restart-service");

    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "Restart a service",
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Restart one of the platform services in staging or production.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Needs approval unless Environment is staging."),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Service")).toBeInTheDocument();
    expect(submitButton()).toBeEnabled();
    expect(document.title).toBe("Restart a service · Northwind Ops Portal");
    expect(
      screen.queryByText("Filled in from your description. Check each value."),
    ).not.toBeInTheDocument();
  });

  it("shows a busy skeleton under \"New request\" while the catalog loads", async () => {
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
    openForm();

    expect(
      await screen.findByRole("heading", { level: 1, name: "New request" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Loading the form…").closest('[aria-busy="true"]'),
    ).not.toBeNull();

    release();

    expect(
      await screen.findByRole("heading", { level: 1, name: "Access request" }),
    ).toBeInTheDocument();
    expect(screen.queryByText("Loading the form…")).not.toBeInTheDocument();
  });

  it("shows an error with Retry when the catalog cannot be loaded, and the form after Retry", async () => {
    server.use(http.get("/api/catalog", () => HttpResponse.error()));
    const { user } = openForm();

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Could not load the catalog.");
    expect(
      screen.getByRole("heading", { level: 1, name: "New request" }),
    ).toBeInTheDocument();

    server.resetHandlers();
    await user.click(within(alert).getByRole("button", { name: "Retry" }));

    expect(await screen.findByLabelText("Application")).toBeInTheDocument();
  });

  it("says so for an item the catalog does not have, with a way back", async () => {
    openForm("vm");

    expect(
      await screen.findByText("This catalog item doesn't exist."),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: "New request" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Back to the catalog" }),
    ).toHaveAttribute("href", "/catalog");
    expect(
      screen.queryByRole("button", { name: "Submit request" }),
    ).not.toBeInTheDocument();
    expect(document.title).toBe("New request · Northwind Ops Portal");
  });
});

describe("submitting a new request", () => {
  it("posts the item and the fields with a UUID v4 Idempotency-Key and lands on /requests/r-1", async () => {
    const posts = requestsApi();
    const { user, location } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());

    expect(
      await screen.findByRole("heading", { level: 1, name: "Request" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/requests/r-1");
    expect(posts).toHaveLength(1);
    expect(posts[0]?.body).toStrictEqual({
      catalogItemId: "access-request",
      fields: {
        application: "billing-db",
        role: "read",
        justification: "Quarterly audit of invoices",
        duration_days: 30,
      },
    });
    expect(posts[0]?.key).toMatch(UUID_V4);
  });

  it("sends nothing while the form is invalid", async () => {
    const posts = requestsApi();
    const { user } = openForm();

    await user.click(await screen.findByRole("button", { name: "Submit request" }));

    expect(screen.getAllByText("Required")).toHaveLength(4);
    expect(posts).toHaveLength(0);
  });

  it("shows the server's field error under Justification and focuses it", async () => {
    const posts = requestsApi(() =>
      apiError(422, "validation_failed", "Some fields are not valid.", {
        justification: "too_short",
      }),
    );
    const { user, location } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());

    const message = await screen.findByText("At least 10 characters");
    const justification = screen.getByLabelText("Justification");
    expect(justification.closest(".field")).toContainElement(message);
    expect(justification).toHaveFocus();
    expect(justification).toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(submitButton()).toBeEnabled();
    expect(location()).toBe("/new/access-request");
    expect(posts).toHaveLength(1);
  });

  it("sends one POST for a double click", async () => {
    const posts = requestsApi();
    const { user } = openForm();

    await fillAccessRequest(user);
    await user.dblClick(submitButton());

    await screen.findByRole("heading", { level: 1, name: "Request" });
    expect(posts).toHaveLength(1);
  });

  it("reuses the Idempotency-Key when the same request is sent again after a network error", async () => {
    const posts = requestsApi(() => HttpResponse.error());
    const { user, location } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());

    expect(await screen.findByRole("alert")).toHaveTextContent(UNREACHABLE);
    expect(submitButton()).toBeEnabled();
    expect(location()).toBe("/new/access-request");

    await user.click(submitButton());

    await screen.findByRole("heading", { level: 1, name: "Request" });
    expect(posts).toHaveLength(2);
    expect(posts[0]?.key).toMatch(UUID_V4);
    expect(posts[1]?.key).toBe(posts[0]?.key);
    expect(posts[1]?.body).toStrictEqual(posts[0]?.body);
  });

  it("makes a new Idempotency-Key when the request changed after a failure", async () => {
    const posts = requestsApi(
      () => apiError(500, "internal", "Something broke."),
      () => apiError(500, "internal", "Something broke."),
    );
    const { user } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());
    expect(await screen.findByRole("alert")).toHaveTextContent(SERVER_FAILED);

    await user.click(submitButton());
    await waitFor(() => {
      expect(posts).toHaveLength(2);
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(SERVER_FAILED);

    await user.selectOptions(screen.getByLabelText("Role"), "write");
    await user.click(submitButton());

    await screen.findByRole("heading", { level: 1, name: "Request" });
    expect(posts).toHaveLength(3);
    expect(posts[1]?.key).toBe(posts[0]?.key);
    expect(posts[2]?.key).toMatch(UUID_V4);
    expect(posts[2]?.key).not.toBe(posts[0]?.key);
  });

  it.each([
    {
      name: "a 422 for the catalog item",
      answer: () =>
        apiError(422, "validation_failed", "Unknown catalog item.", {
          catalogItemId: "unknown",
        }),
      message: "Unknown catalog item.",
    },
    {
      name: "a 422 that names a field next to a key the form does not have",
      answer: () =>
        apiError(422, "validation_failed", "Some fields are not valid.", {
          justification: "too_short",
          region: "unknown",
        }),
      message: "Some fields are not valid.",
    },
    {
      name: "a 422 without fields",
      answer: () => apiError(422, "validation_failed", "The request is not valid."),
      message: "The request is not valid.",
    },
    {
      name: "a 400",
      answer: () => apiError(400, "bad_request", "The body is not valid JSON."),
      message: "The body is not valid JSON.",
    },
    {
      name: "a 409",
      answer: () => apiError(409, "conflict", "That key is in use."),
      message: "That key is in use.",
    },
    {
      name: "a 500",
      answer: () => apiError(500, "internal", "Something broke."),
      message: SERVER_FAILED,
    },
    {
      name: "a 502 the app cannot read",
      answer: () => new Response("<html>Bad gateway</html>", { status: 502 }),
      message: SERVER_FAILED,
    },
    {
      name: "a 201 the app cannot read",
      answer: () => new Response("not json", { status: 201 }),
      message: SERVER_FAILED,
    },
    {
      name: "a network failure",
      answer: () => HttpResponse.error(),
      message: UNREACHABLE,
    },
  ])("after $name shows \"$message\" and enables the button again", async ({
    answer,
    message,
  }) => {
    const posts = requestsApi(answer);
    const { user, location } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(message);
    expect(alert.textContent).toBe(message);
    expect(submitButton()).toBeEnabled();
    expect(location()).toBe("/new/access-request");
    expect(screen.queryByText("At least 10 characters")).not.toBeInTheDocument();
    expect(posts).toHaveLength(1);
  });

  it("clears the form error when the next attempt starts", async () => {
    requestsApi(() => HttpResponse.error());
    const { user } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());
    await screen.findByRole("alert");
    await user.click(submitButton());

    await screen.findByRole("heading", { level: 1, name: "Request" });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("adds nothing of its own on a 401: the user is signed out", async () => {
    requestsApi(() => unauthorized());
    const { user, location } = openForm();

    await fillAccessRequest(user);
    await user.click(submitButton());

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in" }),
    ).toBeInTheDocument();
    expect(location()).toBe("/signin");
    expect(screen.queryByText(SERVER_FAILED)).not.toBeInTheDocument();
  });
});
