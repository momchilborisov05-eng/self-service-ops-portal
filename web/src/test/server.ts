import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";

import type {
  ApiErrorBody,
  ApiErrorCode,
  FieldErrorCode,
} from "../api/types";
import { catalog, demoUsers, idpUsers, tokenFor } from "./fixtures";

/** An error answer in the API's own shape. */
export function apiError(
  status: number,
  code: ApiErrorCode,
  message: string,
  fields?: Record<string, FieldErrorCode>,
): Response {
  const body: ApiErrorBody = { error: { code, message, fields } };
  return HttpResponse.json(body, { status });
}

/** The API's 401, as it answers a missing, bad or expired token. */
export function unauthorized(): Response {
  const body: ApiErrorBody = {
    error: {
      code: "unauthorized",
      message: "A valid bearer token is required.",
    },
  };
  return HttpResponse.json(body, {
    status: 401,
    headers: { "WWW-Authenticate": 'Bearer realm="ops-portal"' },
  });
}

/**
 * The default handlers: the dev token issuer behind the /idp proxy, the
 * project's real catalog, and an API that holds no requests yet (empty lists,
 * and 404 for any single request). A test adds what it needs with
 * server.use(); any other request fails the test.
 */
export const handlers = [
  http.get("/api/catalog", () => HttpResponse.json(catalog)),
  http.get("/api/requests", () => HttpResponse.json({ items: [] })),
  http.get("/api/approvals", () => HttpResponse.json({ items: [] })),
  http.get("/api/audit", () => HttpResponse.json({ items: [] })),
  http.get("/api/requests/:id", () =>
    apiError(404, "not_found", "The request was not found."),
  ),
  http.get("/idp/users", () => HttpResponse.json(idpUsers)),
  http.post("/idp/token", async ({ request }) => {
    const form = new URLSearchParams(await request.text());
    const user = demoUsers.find(
      (candidate) => candidate.username === form.get("username"),
    );
    if (!user) {
      return HttpResponse.json({ error: "invalid_request" }, { status: 400 });
    }
    return HttpResponse.json({
      access_token: tokenFor(user),
      token_type: "Bearer",
      expires_in: 3600,
    });
  }),
];

export const server = setupServer(...handlers);
