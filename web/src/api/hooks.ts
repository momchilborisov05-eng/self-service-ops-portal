import {
  skipToken,
  useMutation,
  type UseMutationResult,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";

import { useAuth } from "../auth/AuthProvider";
import type { Session } from "../auth/session";
import { trimSpace } from "../lib/text";
import { ApiError, apiFetch } from "./client";
import type { Catalog, PortalRequest, SuggestResult } from "./types";

/** Every query key of the app, so an invalidation names the same key. */
export const queryKeys = {
  catalog: ["catalog"],
  requests: {
    /** The prefix of every list of requests and of every single request. */
    all: ["requests"],
  },
} as const;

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
