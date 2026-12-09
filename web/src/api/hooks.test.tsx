import { act, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { alice, catalog, portalRequest } from "../test/fixtures";
import { renderHookWithProviders, storeSessionFor } from "../test/render";
import { server } from "../test/server";
import { queryKeys, useCatalog, useSubmitRequest, useSuggest } from "./hooks";
import type { SuggestResult } from "./types";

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
