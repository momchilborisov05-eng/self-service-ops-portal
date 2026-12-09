import { screen, waitFor, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { PortalRequest } from "../api/types";
import { bob, portalRequest } from "../test/fixtures";
import { renderWithProviders } from "../test/render";
import { apiError, server } from "../test/server";
import { Approvals } from "./Approvals";

const RESTART = "Restart checkout-api in production";
const ACCESS = "Access request: billing-db (read)";

const restart = portalRequest({
  id: "r-1",
  catalogItemId: "restart-service",
  title: RESTART,
  fields: { service: "checkout-api", environment: "production" },
});
const access = portalRequest({
  id: "r-2",
  title: ACCESS,
  createdAt: "2026-12-09T11:30:00Z",
});

interface Post {
  path: string;
  /** The parsed JSON body, or undefined when the request had none. */
  body: unknown;
}

interface Api {
  pending: PortalRequest[];
  gets: number;
  posts: Post[];
}

/**
 * A small approvals API: GET lists what is pending, a decision answers
 * `decide()` or, without it, takes the request off the list.
 */
function approvalsApi(
  pending: PortalRequest[],
  decide?: (api: Api, id: string) => Response | Promise<Response>,
): Api {
  const api: Api = { pending, gets: 0, posts: [] };
  server.use(
    http.get("/api/approvals", () => {
      api.gets += 1;
      return HttpResponse.json({ items: api.pending });
    }),
    http.post("/api/requests/:id/:action", async ({ request, params }) => {
      const text = await request.text();
      const body: unknown = text === "" ? undefined : JSON.parse(text);
      api.posts.push({ path: new URL(request.url).pathname, body });
      const id = String(params.id);
      if (decide) {
        return decide(api, id);
      }
      const decided = api.pending.find((candidate) => candidate.id === id);
      api.pending = api.pending.filter((candidate) => candidate.id !== id);
      return HttpResponse.json({
        ...decided,
        status: params.action === "approve" ? "approved" : "rejected",
      });
    }),
  );
  return api;
}

async function findRow(title: string): Promise<HTMLElement> {
  const row = (await screen.findByRole("link", { name: title })).closest("li");
  if (!row) {
    throw new Error(`No row for "${title}".`);
  }
  return row;
}

function reasonField(row: HTMLElement): HTMLElement {
  return within(row).getByRole("textbox", { name: /^Reason for rejecting/ });
}

describe("the Approvals page", () => {
  it("shows Bob the pending request of Alice", async () => {
    approvalsApi([restart]);
    renderWithProviders(<Approvals />, { as: bob });

    expect(
      screen.getByRole("heading", { level: 1, name: "Approvals" }),
    ).toBeInTheDocument();
    expect(document.title).toBe("Approvals · Northwind Ops Portal");

    const row = await findRow(RESTART);
    expect(within(row).getByRole("link", { name: RESTART })).toHaveAttribute(
      "href",
      "/requests/r-1",
    );
    expect(row).toHaveTextContent("Alice Petrova");
    expect(within(row).getByText("9 Dec 2026, 10:00 UTC")).toHaveAttribute(
      "datetime",
      "2026-12-09T10:00:00Z",
    );
    expect(within(row).getByRole("button", { name: /^Approve/ })).toBeEnabled();
    expect(within(row).getByRole("button", { name: /^Reject/ })).toBeEnabled();
    expect(within(row).queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("gives the buttons of every row their own names, starting with the visible word", async () => {
    approvalsApi([restart, access]);
    renderWithProviders(<Approvals />, { as: bob });
    await findRow(ACCESS);

    expect(
      screen.getByRole("button", { name: `Approve ${RESTART}` }),
    ).toHaveTextContent(/^Approve/);
    expect(
      screen.getByRole("button", { name: `Reject ${RESTART}` }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: `Approve ${ACCESS}` }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: `Reject ${ACCESS}` }),
    ).toBeInTheDocument();
  });

  it("says so when nothing waits for approval", async () => {
    approvalsApi([]);
    renderWithProviders(<Approvals />, { as: bob });

    expect(
      await screen.findByText("Nothing is waiting for your approval."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("list")).not.toBeInTheDocument();
  });

  it("says that it is loading, in a status region", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("/api/approvals", async () => {
        await gate;
        return HttpResponse.json({ items: [restart] });
      }),
    );
    renderWithProviders(<Approvals />, { as: bob });

    expect(screen.getByRole("status")).toHaveTextContent(
      "Loading approvals...",
    );

    release();

    await findRow(RESTART);
    expect(screen.queryByText("Loading approvals...")).not.toBeInTheDocument();
  });

  it("shows the error with Try again, and loads the list on Try again", async () => {
    server.use(
      http.get("/api/approvals", () =>
        apiError(500, "internal", "Something broke on the server."),
      ),
    );
    const { user } = renderWithProviders(<Approvals />, { as: bob });

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Something broke on the server.");

    approvalsApi([restart]);
    await user.click(within(alert).getByRole("button", { name: "Try again" }));

    await findRow(RESTART);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("Approve", () => {
  it("posts to /approve without a body, and the row goes after the list is asked again", async () => {
    const api = approvalsApi([restart, access]);
    const { user } = renderWithProviders(<Approvals />, { as: bob });
    const row = await findRow(RESTART);
    const getsBefore = api.gets;

    await user.click(within(row).getByRole("button", { name: /^Approve/ }));

    await waitFor(() => {
      expect(screen.queryByRole("link", { name: RESTART })).not.toBeInTheDocument();
    });
    expect(api.posts).toEqual([
      { path: "/api/requests/r-1/approve", body: undefined },
    ]);
    expect(api.gets).toBeGreaterThan(getsBefore);
    expect(screen.getByRole("link", { name: ACCESS })).toBeInTheDocument();
  });

  it("disables the buttons of that row while the decision is on its way, and of no other row", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const api = approvalsApi([restart, access], async (current, id) => {
      await gate;
      current.pending = current.pending.filter((item) => item.id !== id);
      return HttpResponse.json({ ...restart, status: "approved" });
    });
    const { user } = renderWithProviders(<Approvals />, { as: bob });
    const row = await findRow(RESTART);
    const other = await findRow(ACCESS);
    const approve = within(row).getByRole("button", { name: /^Approve/ });

    await user.click(approve);
    await waitFor(() => {
      expect(approve).toBeDisabled();
    });
    expect(within(row).getByRole("button", { name: /^Reject/ })).toBeDisabled();
    expect(
      within(other).getByRole("button", { name: /^Approve/ }),
    ).toBeEnabled();
    expect(within(other).getByRole("button", { name: /^Reject/ })).toBeEnabled();
    await user.click(approve);
    release();

    await waitFor(() => {
      expect(screen.queryByRole("link", { name: RESTART })).not.toBeInTheDocument();
    });
    expect(api.posts).toHaveLength(1);
  });

  it("says in the row that you can't approve your own request after a 403 self_approval", async () => {
    const api = approvalsApi([restart, access], () =>
      apiError(403, "self_approval", "Approvers cannot decide their own."),
    );
    const { user } = renderWithProviders(<Approvals />, { as: bob });
    const row = await findRow(RESTART);
    const other = await findRow(ACCESS);

    await user.click(within(row).getByRole("button", { name: /^Approve/ }));

    const alert = await within(row).findByRole("alert");
    expect(alert).toHaveTextContent("You can't approve your own request.");
    expect(within(other).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(row).getByRole("button", { name: /^Approve/ })).toBeEnabled();
    expect(api.posts).toHaveLength(1);
  });

  it("says that someone else decided after a 409, and asks for the list again", async () => {
    const api = approvalsApi([restart, access], (current, id) => {
      current.pending = current.pending.filter((item) => item.id !== id);
      return apiError(409, "conflict", "The request is not pending approval.");
    });
    const { user } = renderWithProviders(<Approvals />, { as: bob });
    const row = await findRow(RESTART);
    const getsBefore = api.gets;

    await user.click(within(row).getByRole("button", { name: /^Approve/ }));

    expect(
      await screen.findByText("Someone else already decided this request."),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.queryByRole("link", { name: RESTART })).not.toBeInTheDocument();
    });
    expect(api.gets).toBeGreaterThan(getsBefore);
    // The message outlives the row it was about.
    expect(
      screen.getByText("Someone else already decided this request."),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: ACCESS })).toBeInTheDocument();
  });

  it("shows the API's message in the row after any other failure", async () => {
    approvalsApi([restart], () =>
      apiError(403, "forbidden", "Only approvers can decide."),
    );
    const { user } = renderWithProviders(<Approvals />, { as: bob });
    const row = await findRow(RESTART);

    await user.click(within(row).getByRole("button", { name: /^Approve/ }));

    expect(await within(row).findByRole("alert")).toHaveTextContent(
      "Only approvers can decide.",
    );
  });
});

describe("Reject", () => {
  async function openReject(pending = [restart], decide?: Parameters<typeof approvalsApi>[1]) {
    const api = approvalsApi(pending, decide);
    const view = renderWithProviders(<Approvals />, { as: bob });
    const row = await findRow(RESTART);
    const reject = within(row).getByRole("button", { name: /^Reject/ });
    await view.user.click(reject);
    return { api, row, reject, user: view.user };
  }

  function send(row: HTMLElement): HTMLElement {
    return within(row).getByRole("button", { name: /^Send rejection/ });
  }

  it("opens a labelled comment field in that row and moves focus to it", async () => {
    const { row, reject } = await openReject([restart, access]);

    const field = reasonField(row);
    expect(field.tagName).toBe("TEXTAREA");
    expect(field).toHaveAccessibleName(`Reason for rejecting ${RESTART}`);
    expect(field).toHaveFocus();
    expect(field).not.toHaveAttribute("aria-invalid", "true");
    expect(reject).toHaveAttribute("aria-expanded", "true");
    const form = field.closest("form");
    expect(form?.id).toBeTruthy();
    expect(reject).toHaveAttribute("aria-controls", form?.id);
    expect(send(row)).toBeInTheDocument();
    expect(
      within(row).getByRole("button", { name: /^Keep it/ }),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("textbox")).toHaveLength(1);
  });

  it("closes the field on Keep it, sends nothing and returns focus to Reject", async () => {
    const { api, row, reject, user } = await openReject();
    await user.type(reasonField(row), "Not now");

    await user.click(within(row).getByRole("button", { name: /^Keep it/ }));

    expect(within(row).queryByRole("textbox")).not.toBeInTheDocument();
    expect(reject).toHaveAttribute("aria-expanded", "false");
    expect(reject).toHaveFocus();
    expect(api.posts).toEqual([]);
  });

  it.each(["", "  \n\t ", "\u0085 "])(
    "asks for a comment when it is %j, without calling the API",
    async (comment) => {
      const { api, row, user } = await openReject();
      const field = reasonField(row);
      if (comment !== "") {
        await user.click(field);
        await user.paste(comment);
      }

      await user.click(send(row));

      const message = within(row).getByText("A comment is required to reject.");
      expect(field).toHaveAttribute("aria-invalid", "true");
      expect(field).toHaveAccessibleDescription(
        "A comment is required to reject.",
      );
      expect(field.getAttribute("aria-describedby")).toBe(
        message.closest("[id]")?.id,
      );
      expect(field).toHaveFocus();
      expect(api.posts).toEqual([]);
    },
  );

  it("posts the trimmed comment to /reject, and the row goes", async () => {
    const { api, row, user } = await openReject([restart, access]);

    await user.type(reasonField(row), "  Use staging first ");
    await user.click(send(row));

    await waitFor(() => {
      expect(screen.queryByRole("link", { name: RESTART })).not.toBeInTheDocument();
    });
    expect(api.posts).toEqual([
      {
        path: "/api/requests/r-1/reject",
        body: { comment: "Use staging first" },
      },
    ]);
    expect(screen.getByRole("link", { name: ACCESS })).toBeInTheDocument();
  });

  it("clears the message once the comment changes", async () => {
    const { row, user } = await openReject();
    await user.click(send(row));
    expect(
      within(row).getByText("A comment is required to reject."),
    ).toBeInTheDocument();

    await user.type(reasonField(row), "U");

    expect(
      within(row).queryByText("A comment is required to reject."),
    ).not.toBeInTheDocument();
    expect(reasonField(row)).not.toHaveAttribute("aria-invalid", "true");
  });

  it("refuses a comment of 501 code points without calling the API", async () => {
    const { api, row, user } = await openReject();
    const field = reasonField(row);
    await user.click(field);
    // 501 code points, 1002 UTF-16 units.
    await user.paste("\u{1F600}".repeat(501));

    await user.click(send(row));

    expect(
      within(row).getByText("Use at most 500 characters."),
    ).toBeInTheDocument();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(field).toHaveFocus();
    expect(api.posts).toEqual([]);
  });

  it("sends a comment of exactly 500 code points, counted after trimming", async () => {
    const { api, row, user } = await openReject();
    const comment = "\u{1F600}".repeat(500);
    await user.click(reasonField(row));
    await user.paste(`  ${comment}  `);

    await user.click(send(row));

    await waitFor(() => {
      expect(api.posts).toHaveLength(1);
    });
    expect(api.posts[0]?.body).toEqual({ comment });
  });

  it.each([
    ["required", "A comment is required to reject."],
    ["too_long", "Use at most 500 characters."],
  ] as const)(
    "shows the API's 422 for the comment (%s) at the field",
    async (code, text) => {
      const { row, user } = await openReject([restart], () =>
        apiError(422, "validation_failed", "Some fields are not valid.", {
          comment: code,
        }),
      );
      await user.type(reasonField(row), "Use staging first");

      await user.click(send(row));

      expect(await within(row).findByText(text)).toBeInTheDocument();
      const field = reasonField(row);
      expect(field).toHaveAttribute("aria-invalid", "true");
      expect(field).toHaveAccessibleDescription(text);
      expect(field).toHaveValue("Use staging first");
      expect(
        screen.queryByText("Some fields are not valid."),
      ).not.toBeInTheDocument();
    },
  );

  it("shows the same own-request message after a 403 self_approval on a rejection", async () => {
    const { row, user } = await openReject([restart], () =>
      apiError(403, "self_approval", "Approvers cannot decide their own."),
    );
    await user.type(reasonField(row), "Use staging first");

    await user.click(send(row));

    expect(await within(row).findByRole("alert")).toHaveTextContent(
      "You can't approve your own request.",
    );
  });

  it("says that someone else decided after a 409 on a rejection", async () => {
    const { row, user } = await openReject([restart], (current, id) => {
      current.pending = current.pending.filter((item) => item.id !== id);
      return apiError(409, "conflict", "The request is not pending approval.");
    });
    await user.type(reasonField(row), "Use staging first");

    await user.click(send(row));

    expect(
      await screen.findByText("Someone else already decided this request."),
    ).toBeInTheDocument();
    expect(
      await screen.findByText("Nothing is waiting for your approval."),
    ).toBeInTheDocument();
  });
});
