import { isRecord } from "../lib/guards";
import type { FieldErrorCode } from "./types";

/**
 * Every failed API call ends as an ApiError. `status` is the HTTP status, or
 * 0 when no answer arrived. `code` is the API's error code, or one of the two
 * the client adds: "network_error" and "bad_response".
 */
export class ApiError extends Error {
  status: number;
  code: string;
  fields?: Record<string, FieldErrorCode>;

  constructor(
    status: number,
    code: string,
    message: string,
    options: { fields?: Record<string, FieldErrorCode>; cause?: unknown } = {},
  ) {
    super(
      message,
      options.cause === undefined ? undefined : { cause: options.cause },
    );
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.fields = options.fields;
  }
}

type UnauthorizedHandler = (token: string) => void;

let unauthorizedHandler: UnauthorizedHandler | null = null;

/**
 * Registers what happens on a 401. The handler gets the token the API
 * rejected, so it can tell a late answer for an old session from one for the
 * current session. Pass null to remove it.
 */
export function setUnauthorizedHandler(fn: UnauthorizedHandler | null): void {
  unauthorizedHandler = fn;
}

const UNREADABLE = "The server sent an answer the app could not read.";

const FIELD_ERROR_CODES: Record<FieldErrorCode, true> = {
  required: true,
  unknown: true,
  not_in_options: true,
  not_integer: true,
  too_small: true,
  too_large: true,
  too_short: true,
  too_long: true,
  pattern: true,
  not_text: true,
};

function isFieldErrorCode(value: unknown): value is FieldErrorCode {
  return typeof value === "string" && Object.hasOwn(FIELD_ERROR_CODES, value);
}

interface ErrorDetails {
  code: string;
  message: string;
  fields?: Record<string, FieldErrorCode>;
}

/** Reads the API's error body. Null when the body has another shape. */
function readErrorBody(body: unknown): ErrorDetails | null {
  if (!isRecord(body) || !isRecord(body.error)) {
    return null;
  }
  const { code, message, fields } = body.error;
  if (typeof code !== "string" || code === "" || typeof message !== "string") {
    return null;
  }
  if (fields === undefined) {
    return { code, message };
  }
  if (!isRecord(fields)) {
    return null;
  }
  const entries = Object.entries(fields);
  if (
    !entries.every((entry): entry is [string, FieldErrorCode] =>
      isFieldErrorCode(entry[1]),
    )
  ) {
    return null;
  }
  return { code, message, fields: Object.fromEntries(entries) };
}

type Parsed = { ok: true; value: unknown } | { ok: false };

function parseJson(text: string): Parsed {
  try {
    const value: unknown = JSON.parse(text);
    return { ok: true, value };
  } catch {
    return { ok: false };
  }
}

/**
 * Calls the API with the session's token and returns the JSON answer.
 * `path` starts at the site root, for example "/api/requests?mine=true".
 * A 204 or an empty body resolves to undefined. Every failure is an ApiError,
 * except an aborted request: that rethrows the abort error as it is.
 * The caller names the answer's type; the body is not checked against it.
 */
export async function apiFetch<T>(
  path: string,
  init: RequestInit & { token: string; idempotencyKey?: string },
): Promise<T> {
  const { token, idempotencyKey, ...requestInit } = init;
  const headers = new Headers(requestInit.headers);
  headers.set("Authorization", `Bearer ${token}`);
  headers.set("Accept", "application/json");
  if (requestInit.body != null) {
    headers.set("Content-Type", "application/json");
  }
  if (idempotencyKey !== undefined) {
    headers.set("Idempotency-Key", idempotencyKey);
  }

  let response: Response;
  let text: string;
  try {
    // Node's fetch (the tests) does not resolve a relative URL, a browser
    // does. An absolute URL works in both.
    response = await fetch(new URL(path, window.location.origin), {
      ...requestInit,
      headers,
    });
    text = response.status === 204 ? "" : await response.text();
  } catch (error) {
    if (requestInit.signal?.aborted) {
      throw error;
    }
    throw new ApiError(0, "network_error", "The server could not be reached.", {
      cause: error,
    });
  }

  const parsed: Parsed = text === "" ? { ok: false } : parseJson(text);

  if (!response.ok) {
    const details = parsed.ok ? readErrorBody(parsed.value) : null;
    if (response.status === 401) {
      unauthorizedHandler?.(token);
    }
    throw details
      ? new ApiError(response.status, details.code, details.message, {
          fields: details.fields,
        })
      : new ApiError(response.status, "bad_response", UNREADABLE);
  }

  if (text === "") {
    return undefined as T;
  }
  if (!parsed.ok) {
    throw new ApiError(response.status, "bad_response", UNREADABLE);
  }
  return parsed.value as T;
}
