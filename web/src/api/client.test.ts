import { delay, http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";

import { apiError, server, unauthorized } from "../test/server";
import { ApiError, apiFetch, setUnauthorizedHandler } from "./client";

const TOKEN = "test-token";

afterEach(() => {
  setUnauthorizedHandler(null);
});

/** Waits for the request to fail and gives back what it threw. */
function failure(request: Promise<unknown>): Promise<unknown> {
  return request.then(
    () => {
      throw new Error("The request did not fail.");
    },
    (error: unknown) => error,
  );
}

/** Answers every API request with 200 and keeps what was sent. */
function recordRequests(): Request[] {
  const requests: Request[] = [];
  server.use(
    http.all("/api/*", ({ request }) => {
      requests.push(request.clone());
      return HttpResponse.json({ ok: true });
    }),
  );
  return requests;
}

describe("apiFetch", () => {
  it("turns a 422 with the API's error body into an ApiError with the fields", async () => {
    server.use(
      http.post("/api/requests", () =>
        apiError(422, "validation_failed", "Some fields are not valid.", {
          justification: "too_short",
        }),
      ),
    );

    const error = await failure(
      apiFetch("/api/requests", {
        method: "POST",
        token: TOKEN,
        body: JSON.stringify({ catalogItemId: "vm" }),
      }),
    );

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      name: "ApiError",
      status: 422,
      code: "validation_failed",
      message: "Some fields are not valid.",
      fields: { justification: "too_short" },
    });
  });

  it("calls the registered handler once on a 401, with the rejected token, and still throws", async () => {
    const onUnauthorized = vi.fn<(token: string) => void>();
    setUnauthorizedHandler(onUnauthorized);
    server.use(http.get("/api/requests", () => unauthorized()));

    const error = await failure(apiFetch("/api/requests", { token: TOKEN }));

    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    expect(onUnauthorized).toHaveBeenCalledWith(TOKEN);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      status: 401,
      code: "unauthorized",
      message: "A valid bearer token is required.",
    });
  });

  it("accepts a handler that takes no token", async () => {
    let calls = 0;
    setUnauthorizedHandler(() => {
      calls += 1;
    });
    server.use(http.get("/api/requests", () => unauthorized()));

    await failure(apiFetch("/api/requests", { token: TOKEN }));

    expect(calls).toBe(1);
  });

  it("throws on a 401 when no handler is registered", async () => {
    server.use(http.get("/api/requests", () => unauthorized()));

    const error = await failure(apiFetch("/api/requests", { token: TOKEN }));

    expect(error).toMatchObject({ status: 401, code: "unauthorized" });
  });

  it("does not call the 401 handler for another error", async () => {
    const onUnauthorized = vi.fn<(token: string) => void>();
    setUnauthorizedHandler(onUnauthorized);
    server.use(
      http.get("/api/audit", () =>
        apiError(403, "forbidden", "You are not allowed to do this."),
      ),
    );

    const error = await failure(apiFetch("/api/audit", { token: TOKEN }));

    expect(error).toMatchObject({ status: 403, code: "forbidden" });
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("sends the bearer token, asks for JSON and adds nothing else to a plain GET", async () => {
    const requests = recordRequests();

    await apiFetch("/api/requests?mine=true", { token: TOKEN });

    expect(requests).toHaveLength(1);
    const request = requests[0];
    expect(request?.method).toBe("GET");
    expect(request?.url).toBe(
      `${window.location.origin}/api/requests?mine=true`,
    );
    expect(request?.headers.get("authorization")).toBe("Bearer test-token");
    expect(request?.headers.get("accept")).toBe("application/json");
    expect(request?.headers.has("idempotency-key")).toBe(false);
    expect(request?.headers.has("content-type")).toBe(false);
  });

  it("sends the Idempotency-Key header when given, and a JSON content type with a body", async () => {
    const requests = recordRequests();
    const body = JSON.stringify({ catalogItemId: "vm" });

    await apiFetch("/api/requests", {
      method: "POST",
      token: TOKEN,
      idempotencyKey: "key-1",
      body,
    });

    expect(requests).toHaveLength(1);
    const request = requests[0];
    expect(request?.method).toBe("POST");
    expect(request?.headers.get("authorization")).toBe("Bearer test-token");
    expect(request?.headers.get("idempotency-key")).toBe("key-1");
    expect(request?.headers.get("content-type")).toBe("application/json");
    await expect(request?.text()).resolves.toBe(body);
  });

  it("resolves with the parsed JSON body", async () => {
    server.use(
      http.get("/api/catalog", () => HttpResponse.json({ items: [] })),
    );

    await expect(
      apiFetch<{ items: string[] }>("/api/catalog", { token: TOKEN }),
    ).resolves.toEqual({ items: [] });
  });

  it("resolves with undefined on a 204", async () => {
    server.use(
      http.post(
        "/api/requests/r-1/cancel",
        () => new HttpResponse(null, { status: 204 }),
      ),
    );

    await expect(
      apiFetch("/api/requests/r-1/cancel", { method: "POST", token: TOKEN }),
    ).resolves.toBeUndefined();
  });

  it("resolves with undefined on a 200 with an empty body", async () => {
    server.use(
      http.get("/api/empty", () => new HttpResponse(null, { status: 200 })),
    );

    await expect(
      apiFetch("/api/empty", { token: TOKEN }),
    ).resolves.toBeUndefined();
  });

  it("reports a non-2xx answer without the API's error body as bad_response", async () => {
    server.use(
      http.get("/api/catalog", () =>
        HttpResponse.text("<html>Bad Gateway</html>", { status: 502 }),
      ),
    );

    const error = await failure(apiFetch("/api/catalog", { token: TOKEN }));

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 502, code: "bad_response" });
  });

  it("reports an error body with an unknown field code as bad_response", async () => {
    server.use(
      http.post("/api/requests", () =>
        HttpResponse.json(
          {
            error: {
              code: "validation_failed",
              message: "Some fields are not valid.",
              fields: { justification: "made_up" },
            },
          },
          { status: 422 },
        ),
      ),
    );

    const error = await failure(
      apiFetch("/api/requests", { method: "POST", token: TOKEN, body: "{}" }),
    );

    expect(error).toMatchObject({ status: 422, code: "bad_response" });
  });

  it("reports a 2xx body that is not JSON as bad_response", async () => {
    server.use(
      http.get("/api/catalog", () => HttpResponse.text("<html>hello</html>")),
    );

    const error = await failure(apiFetch("/api/catalog", { token: TOKEN }));

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 200, code: "bad_response" });
  });

  it("reports a network failure as network_error with status 0", async () => {
    server.use(http.get("/api/catalog", () => HttpResponse.error()));

    const error = await failure(apiFetch("/api/catalog", { token: TOKEN }));

    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 0, code: "network_error" });
  });

  it("rethrows the abort error unchanged when the request is aborted", async () => {
    server.use(
      http.get("/api/catalog", async () => {
        await delay(50);
        return HttpResponse.json({ items: [] });
      }),
    );
    const controller = new AbortController();
    const reason = new Error("The page was left.");

    const pending = failure(
      apiFetch("/api/catalog", { token: TOKEN, signal: controller.signal }),
    );
    controller.abort(reason);

    expect(await pending).toBe(reason);
  });

  it("logs nothing, also when a request fails", async () => {
    const spies = (["debug", "error", "info", "log", "warn"] as const).map(
      (method) => vi.spyOn(console, method),
    );
    server.use(
      http.get("/api/catalog", () =>
        HttpResponse.text("<html>Bad Gateway</html>", { status: 502 }),
      ),
      http.get("/api/requests", () => unauthorized()),
    );

    await failure(apiFetch("/api/catalog", { token: TOKEN }));
    await failure(apiFetch("/api/requests", { token: TOKEN }));

    for (const spy of spies) {
      expect(spy).not.toHaveBeenCalled();
    }
  });
});
