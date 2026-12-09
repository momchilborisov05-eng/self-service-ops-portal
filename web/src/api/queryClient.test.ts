import { describe, expect, it, vi } from "vitest";

import { ApiError } from "./client";
import { createQueryClient, shouldRetryQuery } from "./queryClient";

describe("shouldRetryQuery", () => {
  it.each([400, 401, 403, 404, 409, 422, 429, 499])(
    "never retries a %i answer",
    (status) => {
      const error = new ApiError(status, "bad_request", "No.");

      expect(shouldRetryQuery(0, error)).toBe(false);
      expect(shouldRetryQuery(1, error)).toBe(false);
    },
  );

  it.each([
    ["a 500 answer", new ApiError(500, "internal", "Something broke.")],
    ["a 503 answer", new ApiError(503, "upstream_unavailable", "Try later.")],
    [
      "a network failure",
      new ApiError(0, "network_error", "The server could not be reached."),
    ],
    ["an error that is not an ApiError", new Error("boom")],
  ])("retries %s twice, then gives up", (_name, error) => {
    expect(shouldRetryQuery(0, error)).toBe(true);
    expect(shouldRetryQuery(1, error)).toBe(true);
    expect(shouldRetryQuery(2, error)).toBe(false);
  });
});

describe("createQueryClient", () => {
  it("asks once for a query that fails with a 404", async () => {
    const queryClient = createQueryClient();
    const queryFn = vi.fn(() =>
      Promise.reject(new ApiError(404, "not_found", "No such request.")),
    );

    await expect(
      queryClient.query({ queryKey: ["missing"], queryFn, retryDelay: 0 }),
    ).rejects.toMatchObject({ status: 404 });

    expect(queryFn).toHaveBeenCalledTimes(1);
  });

  it("asks three times for a query that keeps failing with a 500", async () => {
    const queryClient = createQueryClient();
    const queryFn = vi.fn(() =>
      Promise.reject(new ApiError(500, "internal", "Something broke.")),
    );

    await expect(
      queryClient.query({ queryKey: ["broken"], queryFn, retryDelay: 0 }),
    ).rejects.toMatchObject({ status: 500 });

    expect(queryFn).toHaveBeenCalledTimes(3);
  });

  it("never retries a mutation", () => {
    const queryClient = createQueryClient();

    expect(queryClient.getDefaultOptions().mutations?.retry).toBe(false);
  });

  it("gives every caller its own client", () => {
    expect(createQueryClient()).not.toBe(createQueryClient());
  });
});
