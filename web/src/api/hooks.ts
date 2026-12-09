import {
  skipToken,
  useMutation,
  type UseMutationResult,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";

import { createContext, useContext } from "react";

import { useAuth } from "../auth/AuthProvider";
import type { Session } from "../auth/session";
import { trimSpace } from "../lib/text";
import { ApiError, apiFetch } from "./client";
import type {
  Catalog,
  PortalEvent,
  PortalRequest,
  SuggestResult,
} from "./types";

/** Every query key of the app, so an invalidation names the same key. */
export const queryKeys = {
  catalog: ["catalog"],
  requests: {
    /** The prefix of every list of requests and of every single request. */
    all: ["requests"],
    mine: ["requests", "mine"],
    everyone: ["requests", "everyone"],
    detail: (id: string) => ["requests", "detail", id] as const,
  },
  approvals: ["approvals"],
  audit: (limit: number | undefined) => ["audit", limit ?? "default"] as const,
} as const;

/**
 * How often a request page asks again while the request is on its way to a
 * final status, in milliseconds. The tests set a short one.
 */
export const PollIntervalContext = createContext<number>(2000);

const CATALOG_STALE_MS = 5 * 60 * 1000;

/** The token for a call. The pages that call the API are behind sign-in. */
function tokenOf(session: Session | null): string {
  if (!session) {
    throw new ApiError(401, "unauthorized", "Sign in to continue.");
  }
  return session.token;
}

/** The service catalog. It asks for nothing while nobody is signed in. */
export function useCatalog(): UseQueryResult<Catalog> {
  const { session } = useAuth();
  return useQuery({
    queryKey: queryKeys.catalog,
    queryFn: session
      ? ({ signal }) =>
          apiFetch<Catalog>("/api/catalog", { token: session.token, signal })
      : skipToken,
    staleTime: CATALOG_STALE_MS,
  });
}

/** Asks the API which catalog item fits a description in plain words. */
export function useSuggest(): UseMutationResult<
  SuggestResult,
  ApiError,
  string
> {
  const { session } = useAuth();
  return useMutation<SuggestResult, ApiError, string>({
    mutationFn: async (text) =>
      apiFetch<SuggestResult>("/api/suggest", {
        method: "POST",
        token: tokenOf(session),
        body: JSON.stringify({ text: trimSpace(text) }),
      }),
  });
}

export interface SubmitRequestInput {
  catalogItemId: string;
  fields: Record<string, unknown>;
  /** The API creates one request per key, however often it is sent. */
  idempotencyKey: string;
}

/** Creates a request. A success marks every list of requests as stale. */
export function useSubmitRequest(): UseMutationResult<
  PortalRequest,
  ApiError,
  SubmitRequestInput
> {
  const { session } = useAuth();
  const queryClient = useQueryClient();
  return useMutation<PortalRequest, ApiError, SubmitRequestInput>({
    mutationFn: async ({ catalogItemId, fields, idempotencyKey }) =>
      apiFetch<PortalRequest>("/api/requests", {
        method: "POST",
        token: tokenOf(session),
        idempotencyKey,
        body: JSON.stringify({ catalogItemId, fields }),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.requests.all });
    },
  });
}

/** Gets a list the API wraps as `{ items: [...] }`. */
function useList<T>(
  queryKey: readonly unknown[],
  path: string,
  enabled = true,
): UseQueryResult<T[], ApiError> {
  const { session } = useAuth();
  return useQuery<T[], ApiError>({
    queryKey,
    queryFn:
      session && enabled
        ? async ({ signal }) =>
            (
              await apiFetch<{ items: T[] }>(path, {
                token: session.token,
                signal,
              })
            ).items
        : skipToken,
  });
}

/** The requests of the signed-in user, newest first. */
export function useMyRequests(): UseQueryResult<PortalRequest[], ApiError> {
  return useList<PortalRequest>(
    queryKeys.requests.mine,
    "/api/requests?mine=true",
  );
}

/** Every request. The API answers admins only, so it asks only when enabled. */
export function useAllRequests(
  enabled: boolean,
): UseQueryResult<PortalRequest[], ApiError> {
  return useList<PortalRequest>(
    queryKeys.requests.everyone,
    "/api/requests",
    enabled,
  );
}

/** The requests that wait for an approver. */
export function useApprovals(): UseQueryResult<PortalRequest[], ApiError> {
  return useList<PortalRequest>(queryKeys.approvals, "/api/approvals");
}

/** The audit log, newest first. Without a limit the API picks its default. */
export function useAudit(
  limit?: number,
): UseQueryResult<PortalEvent[], ApiError> {
  return useList<PortalEvent>(
    queryKeys.audit(limit),
    limit === undefined ? "/api/audit" : `/api/audit?limit=${String(limit)}`,
  );
}

/** One request with its history, as GET /api/requests/{id} answers. */
export interface RequestWithEvents {
  request: PortalRequest;
  events: PortalEvent[];
}

/**
 * One request and its events. While the request is approved or running it
 * asks again every PollIntervalContext milliseconds, because the run moves
 * on without the user. It stops at any other status and after an error, and
 * it does not ask while the tab is in the background.
 */
export function useRequest(
  id: string,
): UseQueryResult<RequestWithEvents, ApiError> {
  const { session } = useAuth();
  const pollMs = useContext(PollIntervalContext);
  return useQuery<RequestWithEvents, ApiError>({
    queryKey: queryKeys.requests.detail(id),
    queryFn: session
      ? ({ signal }) =>
          apiFetch<RequestWithEvents>(
            `/api/requests/${encodeURIComponent(id)}`,
            { token: session.token, signal },
          )
      : skipToken,
    refetchInterval: (query) => {
      if (query.state.status === "error") {
        return false;
      }
      const status = query.state.data?.request.status;
      return status === "approved" || status === "running" ? pollMs : false;
    },
    refetchIntervalInBackground: false,
  });
}

export interface DecisionInput {
  id: string;
  action: "approve" | "reject" | "cancel";
  comment?: string;
}

/**
 * Approves, rejects or cancels a request. The answer replaces the cached
 * request and every list is marked stale. A 409 means the cache is behind
 * the server, so it marks the same data stale.
 */
export function useDecision(): UseMutationResult<
  PortalRequest,
  ApiError,
  DecisionInput
> {
  const { session } = useAuth();
  const queryClient = useQueryClient();
  const markStale = () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.requests.all });
    void queryClient.invalidateQueries({ queryKey: queryKeys.approvals });
    void queryClient.invalidateQueries({ queryKey: ["audit"] });
  };
  return useMutation<PortalRequest, ApiError, DecisionInput>({
    mutationFn: async ({ id, action, comment }) => {
      const trimmed = trimSpace(comment ?? "");
      return apiFetch<PortalRequest>(
        `/api/requests/${encodeURIComponent(id)}/${action}`,
        {
          method: "POST",
          token: tokenOf(session),
          body:
            trimmed === "" ? undefined : JSON.stringify({ comment: trimmed }),
        },
      );
    },
    onSuccess: (request, { id }) => {
      queryClient.setQueryData<RequestWithEvents>(
        queryKeys.requests.detail(id),
        (cached) => (cached ? { ...cached, request } : undefined),
      );
      markStale();
    },
    onError: (error) => {
      if (error.status === 409) {
        markStale();
      }
    },
  });
}
