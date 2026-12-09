import { act, waitFor } from "@testing-library/react";
import { http, HttpResponse, type JsonBodyType } from "msw";
import { describe, expect, it } from "vitest";

import {
  alice,
  bob,
  carol,
  catalog,
  portalEvent,
  portalRequest,
} from "../test/fixtures";
import { renderHookWithProviders, storeSessionFor } from "../test/render";
import { apiError, server } from "../test/server";
import {
  queryKeys,
  useAllRequests,
  useApprovals,
  useAudit,
  useCatalog,
  useDecision,
  useMyRequests,
  useRequest,
  useSubmitRequest,
  useSuggest,
} from "./hooks";
import type { PortalRequest, SuggestResult } from "./types";

interface Seen {
  authorization: string | null;
  idempotencyKey: string | null;
  contentType: string | null;
  body: unknown;
}

async function record(request: Request): Promise<Seen> {
  const text = await request.text();
  const body: unknown = text === "" ? undefined : JSON.parse(text);
  return {
    authorization: request.headers.get("authorization"),
    idempotencyKey: request.headers.get("idempotency-key"),
    contentType: request.headers.get("content-type"),
    body,
  };
}

const suggestion: SuggestResult = {
  catalogItemId: "restart-service",
  fields: { service: "checkout-api" },
  confidence: 0.5,
  explanation: "Matched keywords: restart.",
  source: "offline",
};

describe("queryKeys", () => {
  it("names the catalog and the requests", () => {
    expect(queryKeys.catalog).toEqual(["catalog"]);
    expect(queryKeys.requests.all).toEqual(["requests"]);
  });
});

describe("useCatalog", () => {
  it("gets /api/catalog with the session's token", async () => {
    const session = storeSessionFor(alice);
    const seen: Seen[] = [];
    server.use(
      http.get("/api/catalog", async ({ request }) => {
        seen.push(await record(request));
        return HttpResponse.json(catalog);
      }),
    );

    const { result } = renderHookWithProviders(() => useCatalog());

    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    expect(result.current.data).toEqual(catalog);
    expect(seen).toHaveLength(1);
    expect(seen[0]?.authorization).toBe(`Bearer ${session.token}`);
  });

  it("asks for nothing while nobody is signed in", () => {
    const { result } = renderHookWithProviders(() => useCatalog());

    expect(result.current.fetchStatus).toBe("idle");
    expect(result.current.isPending).toBe(true);
  });
});

describe("useSuggest", () => {
  it("posts the trimmed text with the session's token", async () => {
    const session = storeSessionFor(alice);
    const seen: Seen[] = [];
    server.use(
      http.post("/api/suggest", async ({ request }) => {
        seen.push(await record(request));
        return HttpResponse.json(suggestion);
      }),
    );
    const { result } = renderHookWithProviders(() => useSuggest());

    let answer: SuggestResult | undefined;
    await act(async () => {
      answer = await result.current.mutateAsync(
        "\u0085  restart checkout-api \n ",
      );
    });

    expect(answer).toEqual(suggestion);
    expect(seen).toHaveLength(1);
    expect(seen[0]?.body).toEqual({ text: "restart checkout-api" });
    expect(seen[0]?.authorization).toBe(`Bearer ${session.token}`);
    expect(seen[0]?.contentType).toMatch(/^application\/json/);
    expect(seen[0]?.idempotencyKey).toBeNull();
  });
});

describe("useSubmitRequest", () => {
  const fields = { service: "checkout-api", environment: "staging" };

  it("posts the item and the fields with the Idempotency-Key header", async () => {
    const session = storeSessionFor(alice);
    const created = portalRequest();
    const seen: Seen[] = [];
    server.use(
      http.post("/api/requests", async ({ request }) => {
        seen.push(await record(request));
        return HttpResponse.json(created, { status: 201 });
      }),
    );
    const { result } = renderHookWithProviders(() => useSubmitRequest());

    let answer: unknown;
    await act(async () => {
      answer = await result.current.mutateAsync({
        catalogItemId: "rotate-secret",
        fields,
        idempotencyKey: "key-1",
      });
    });

    expect(answer).toEqual(created);
    expect(seen).toHaveLength(1);
    expect(seen[0]?.body).toEqual({ catalogItemId: "rotate-secret", fields });
    expect(seen[0]?.idempotencyKey).toBe("key-1");
    expect(seen[0]?.authorization).toBe(`Bearer ${session.token}`);
  });

  it("marks the request lists stale after a submit, and nothing else", async () => {
    storeSessionFor(alice);
    server.use(
      http.post("/api/requests", () =>
        HttpResponse.json(portalRequest(), { status: 201 }),
      ),
    );
    const { result, queryClient } = renderHookWithProviders(() =>
      useSubmitRequest(),
    );
    const mine = [...queryKeys.requests.all, "mine"];
    queryClient.setQueryData(mine, []);
    queryClient.setQueryData(queryKeys.catalog, catalog);

    await act(async () => {
      await result.current.mutateAsync({
        catalogItemId: "rotate-secret",
        fields,
        idempotencyKey: "key-2",
      });
    });

    expect(queryClient.getQueryState(mine)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(queryKeys.catalog)?.isInvalidated).toBe(
      false,
    );
  });

  it("leaves the request lists alone after a failed submit", async () => {
    storeSessionFor(alice);
    server.use(http.post("/api/requests", () => HttpResponse.error()));
    const { result, queryClient } = renderHookWithProviders(() =>
      useSubmitRequest(),
    );
    const mine = [...queryKeys.requests.all, "mine"];
    queryClient.setQueryData(mine, []);

    await act(async () => {
      await expect(
        result.current.mutateAsync({
          catalogItemId: "rotate-secret",
          fields,
          idempotencyKey: "key-3",
        }),
      ).rejects.toMatchObject({ status: 0, code: "network_error" });
    });

    expect(queryClient.getQueryState(mine)?.isInvalidated).toBe(false);
  });
});

describe("the request, approval and audit keys", () => {
  it("keeps everything request-shaped under the requests prefix", () => {
    expect(queryKeys.requests.mine).toEqual(["requests", "mine"]);
    expect(queryKeys.requests.everyone).toEqual(["requests", "everyone"]);
    expect(queryKeys.requests.detail("r-1")).toEqual([
      "requests",
      "detail",
      "r-1",
    ]);
  });

  it("names the approvals and the audit log", () => {
    expect(queryKeys.approvals).toEqual(["approvals"]);
    expect(queryKeys.audit(undefined)).toEqual(["audit", "default"]);
    expect(queryKeys.audit(25)).toEqual(["audit", 25]);
  });
});

/** Answers GET `path` with `body` and returns the URLs and tokens it saw. */
function listApi(
  path: string,
  body: JsonBodyType,
): { url: string; authorization: string | null }[] {
  const seen: { url: string; authorization: string | null }[] = [];
  server.use(
    http.get(path, ({ request }) => {
      const url = new URL(request.url);
      seen.push({
        url: url.pathname + url.search,
        authorization: request.headers.get("authorization"),
      });
      return HttpResponse.json(body);
    }),
  );
  return seen;
}

describe("the list hooks", () => {
  const requests = [portalRequest(), portalRequest({ id: "r-2" })];

  it("useMyRequests gets /api/requests?mine=true and unwraps the items", async () => {
    const session = storeSessionFor(alice);
    const seen = listApi("/api/requests", { items: requests });

    const { result } = renderHookWithProviders(() => useMyRequests());

    await waitFor(() => {
      expect(result.current.data).toEqual(requests);
    });
    expect(seen).toEqual([
      {
        url: "/api/requests?mine=true",
        authorization: `Bearer ${session.token}`,
      },
    ]);
  });

  it("useAllRequests gets /api/requests without mine", async () => {
    storeSessionFor(carol);
    const seen = listApi("/api/requests", { items: requests });

    const { result } = renderHookWithProviders(() => useAllRequests(true));

    await waitFor(() => {
      expect(result.current.data).toEqual(requests);
    });
    expect(seen.map((call) => call.url)).toEqual(["/api/requests"]);
  });

  it("useAllRequests asks for nothing while it is off", () => {
    storeSessionFor(carol);
    const seen = listApi("/api/requests", { items: requests });

    const { result } = renderHookWithProviders(() => useAllRequests(false));

    expect(result.current.fetchStatus).toBe("idle");
    expect(seen).toEqual([]);
  });

  it("keeps the two request lists apart in the cache", async () => {
    storeSessionFor(carol);
    listApi("/api/requests", { items: requests });

    const { result, queryClient } = renderHookWithProviders(() => ({
      mine: useMyRequests(),
      everyone: useAllRequests(true),
    }));

    await waitFor(() => {
      expect(result.current.mine.isSuccess).toBe(true);
      expect(result.current.everyone.isSuccess).toBe(true);
    });
    expect(queryClient.getQueryData(queryKeys.requests.mine)).toEqual(requests);
    expect(queryClient.getQueryData(queryKeys.requests.everyone)).toEqual(
      requests,
    );
  });

  it("useApprovals gets /api/approvals and unwraps the items", async () => {
    storeSessionFor(bob);
    const seen = listApi("/api/approvals", { items: requests });

    const { result } = renderHookWithProviders(() => useApprovals());

    await waitFor(() => {
      expect(result.current.data).toEqual(requests);
    });
    expect(seen.map((call) => call.url)).toEqual(["/api/approvals"]);
  });

  it("useAudit gets /api/audit without a limit by default", async () => {
    storeSessionFor(carol);
    const events = [portalEvent({ requestTitle: "Access request" })];
    const seen = listApi("/api/audit", { items: events });

    const { result } = renderHookWithProviders(() => useAudit());

    await waitFor(() => {
      expect(result.current.data).toEqual(events);
    });
    expect(seen.map((call) => call.url)).toEqual(["/api/audit"]);
  });

  it("useAudit sends the limit it is given", async () => {
    storeSessionFor(carol);
    const seen = listApi("/api/audit", { items: [] });

    const { result } = renderHookWithProviders(() => useAudit(25));

    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    expect(seen.map((call) => call.url)).toEqual(["/api/audit?limit=25"]);
  });

  it("asks for nothing while nobody is signed in", () => {
    const { result } = renderHookWithProviders(() => ({
      mine: useMyRequests(),
      approvals: useApprovals(),
      audit: useAudit(),
      request: useRequest("r-1"),
    }));

    expect(result.current.mine.fetchStatus).toBe("idle");
    expect(result.current.approvals.fetchStatus).toBe("idle");
    expect(result.current.audit.fetchStatus).toBe("idle");
    expect(result.current.request.fetchStatus).toBe("idle");
  });
});

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

describe("useRequest", () => {
  it("gets the request and its events, with the id encoded", async () => {
    storeSessionFor(alice);
    const answer = {
      request: portalRequest({ id: "a/b c" }),
      events: [portalEvent({ requestId: "a/b c" })],
    };
    const seen = listApi("/api/requests/:id", answer);

    const { result } = renderHookWithProviders(() => useRequest("a/b c"));

    await waitFor(() => {
      expect(result.current.data).toEqual(answer);
    });
    expect(seen.map((call) => call.url)).toEqual(["/api/requests/a%2Fb%20c"]);
  });

  it.each(["approved", "running"] as const)(
    "asks again every pollMs while the request is %s, and stops at the final status",
    async (moving) => {
      storeSessionFor(alice);
      let calls = 0;
      server.use(
        http.get("/api/requests/:id", () => {
          calls += 1;
          return HttpResponse.json({
            request: portalRequest({
              status: calls < 3 ? moving : "succeeded",
            }),
            events: [],
          });
        }),
      );

      const { result } = renderHookWithProviders(() => useRequest("r-1"), {
        pollMs: 20,
      });

      await waitFor(() => {
        expect(result.current.data?.request.status).toBe("succeeded");
      });
      const callsAtTheEnd = calls;
      await act(() => sleep(100));
      expect(calls).toBe(callsAtTheEnd);
    },
  );

  it.each([
    "submitted",
    "pending_approval",
    "succeeded",
    "failed",
    "rejected",
    "cancelled",
  ] as const)("does not ask again while the request is %s", async (status) => {
    storeSessionFor(alice);
    let calls = 0;
    server.use(
      http.get("/api/requests/:id", () => {
        calls += 1;
        return HttpResponse.json({
          request: portalRequest({ status }),
          events: [],
        });
      }),
    );

    const { result } = renderHookWithProviders(() => useRequest("r-1"), {
      pollMs: 20,
    });

    await waitFor(() => {
      expect(result.current.isSuccess).toBe(true);
    });
    const callsAfterLoading = calls;
    await act(() => sleep(100));
    expect(calls).toBe(callsAfterLoading);
  });

  it("stops asking after an error", async () => {
    storeSessionFor(alice);
    let calls = 0;
    server.use(
      http.get("/api/requests/:id", () => {
        calls += 1;
        return calls === 1
          ? HttpResponse.json({
              request: portalRequest({ status: "running" }),
              events: [],
            })
          : apiError(404, "not_found", "The request was not found.");
      }),
    );

    const { result } = renderHookWithProviders(() => useRequest("r-1"), {
      pollMs: 20,
    });

    await waitFor(() => {
      expect(result.current.isError).toBe(true);
    });
    const callsAtTheError = calls;
    await act(() => sleep(100));
    expect(calls).toBe(callsAtTheError);
  });
});

describe("useDecision", () => {
  interface Post {
    path: string;
    seen: Seen;
  }

  /** Answers every decision route with `answer` and returns the posts. */
  function decisionApi(answer: () => Response): Post[] {
    const posts: Post[] = [];
    server.use(
      http.post("/api/requests/:id/:action", async ({ request }) => {
        posts.push({
          path: new URL(request.url).pathname,
          seen: await record(request),
        });
        return answer();
      }),
    );
    return posts;
  }

  it("posts a trimmed comment as the body", async () => {
    const session = storeSessionFor(bob);
    const rejected = portalRequest({ status: "rejected" });
    const posts = decisionApi(() => HttpResponse.json(rejected));
    const { result } = renderHookWithProviders(() => useDecision());

    let answer: PortalRequest | undefined;
    await act(async () => {
      answer = await result.current.mutateAsync({
        id: "r-1",
        action: "reject",
        comment: "\u0085 Use staging first \n",
      });
    });

    expect(answer).toEqual(rejected);
    expect(posts).toHaveLength(1);
    expect(posts[0]?.path).toBe("/api/requests/r-1/reject");
    expect(posts[0]?.seen.body).toEqual({ comment: "Use staging first" });
    expect(posts[0]?.seen.contentType).toMatch(/^application\/json/);
    expect(posts[0]?.seen.authorization).toBe(`Bearer ${session.token}`);
  });

  it.each([{ comment: undefined }, { comment: "" }, { comment: " \n\t " }])(
    "sends no body when the comment is $comment",
    async ({ comment }) => {
      storeSessionFor(bob);
      const posts = decisionApi(() =>
        HttpResponse.json(portalRequest({ status: "approved" })),
      );
      const { result } = renderHookWithProviders(() => useDecision());

      await act(async () => {
        await result.current.mutateAsync({
          id: "r-1",
          action: "approve",
          comment,
        });
      });

      expect(posts[0]?.path).toBe("/api/requests/r-1/approve");
      expect(posts[0]?.seen.body).toBeUndefined();
      expect(posts[0]?.seen.contentType).toBeNull();
    },
  );

  it("encodes the id and posts a cancel to /cancel", async () => {
    storeSessionFor(alice);
    const posts = decisionApi(() =>
      HttpResponse.json(portalRequest({ id: "a/b", status: "cancelled" })),
    );
    const { result } = renderHookWithProviders(() => useDecision());

    await act(async () => {
      await result.current.mutateAsync({ id: "a/b", action: "cancel" });
    });

    expect(posts[0]?.path).toBe("/api/requests/a%2Fb/cancel");
  });

  it("puts the answer into the cached request, keeps its events and marks the lists stale", async () => {
    storeSessionFor(bob);
    const approved = portalRequest({ status: "approved" });
    decisionApi(() => HttpResponse.json(approved));
    const { result, queryClient } = renderHookWithProviders(() =>
      useDecision(),
    );
    const events = [portalEvent()];
    const detail = queryKeys.requests.detail("r-1");
    queryClient.setQueryData(detail, { request: portalRequest(), events });
    queryClient.setQueryData(queryKeys.requests.mine, []);
    queryClient.setQueryData(queryKeys.approvals, []);
    queryClient.setQueryData(queryKeys.audit(undefined), []);
    queryClient.setQueryData(queryKeys.catalog, catalog);

    await act(async () => {
      await result.current.mutateAsync({ id: "r-1", action: "approve" });
    });

    expect(queryClient.getQueryData(detail)).toEqual({
      request: approved,
      events,
    });
    for (const key of [
      detail,
      queryKeys.requests.mine,
      queryKeys.approvals,
      queryKeys.audit(undefined),
    ]) {
      expect(queryClient.getQueryState(key)?.isInvalidated).toBe(true);
    }
    expect(queryClient.getQueryState(queryKeys.catalog)?.isInvalidated).toBe(
      false,
    );
  });

  it("does not invent a cached request that was never loaded", async () => {
    storeSessionFor(bob);
    decisionApi(() => HttpResponse.json(portalRequest({ status: "approved" })));
    const { result, queryClient } = renderHookWithProviders(() =>
      useDecision(),
    );

    await act(async () => {
      await result.current.mutateAsync({ id: "r-1", action: "approve" });
    });

    expect(
      queryClient.getQueryData(queryKeys.requests.detail("r-1")),
    ).toBeUndefined();
  });

  it("marks the same data stale after a 409, because it is out of date", async () => {
    storeSessionFor(bob);
    decisionApi(() =>
      apiError(409, "conflict", "The request is not pending approval."),
    );
    const { result, queryClient } = renderHookWithProviders(() =>
      useDecision(),
    );
    queryClient.setQueryData(queryKeys.requests.mine, []);
    queryClient.setQueryData(queryKeys.approvals, []);

    await act(async () => {
      await expect(
        result.current.mutateAsync({ id: "r-1", action: "approve" }),
      ).rejects.toMatchObject({ status: 409, code: "conflict" });
    });

    expect(
      queryClient.getQueryState(queryKeys.requests.mine)?.isInvalidated,
    ).toBe(true);
    expect(queryClient.getQueryState(queryKeys.approvals)?.isInvalidated).toBe(
      true,
    );
  });

  it("leaves the cache alone after any other failure", async () => {
    storeSessionFor(bob);
    decisionApi(() =>
      apiError(403, "self_approval", "You cannot decide your own request."),
    );
    const { result, queryClient } = renderHookWithProviders(() =>
      useDecision(),
    );
    queryClient.setQueryData(queryKeys.approvals, []);

    await act(async () => {
      await expect(
        result.current.mutateAsync({ id: "r-1", action: "approve" }),
      ).rejects.toMatchObject({ status: 403, code: "self_approval" });
    });

    expect(queryClient.getQueryState(queryKeys.approvals)?.isInvalidated).toBe(
      false,
    );
  });
});
