// The JSON shapes of the API. They mirror api/openapi.yaml: when a schema
// changes there, it changes here.

/** The status of a request (RequestStatus in the OpenAPI file). */
export type Status =
  | "submitted"
  | "pending_approval"
  | "approved"
  | "running"
  | "succeeded"
  | "failed"
  | "rejected"
  | "cancelled";

/** Why one field of a new request was refused. */
export type FieldErrorCode =
  | "required"
  | "unknown"
  | "not_in_options"
  | "not_integer"
  | "too_small"
  | "too_large"
  | "too_short"
  | "too_long"
  | "pattern"
  | "not_text";

/** The codes the API puts into an error body. */
export type ApiErrorCode =
  | "bad_request"
  | "unauthorized"
  | "forbidden"
  | "self_approval"
  | "not_found"
  | "method_not_allowed"
  | "conflict"
  | "payload_too_large"
  | "validation_failed"
  | "internal";

export interface Person {
  sub: string;
  name: string;
}

/** One input of a catalog item (CatalogField in the OpenAPI file). */
export interface FieldSpec {
  name: string;
  label: string;
  type: "enum" | "text" | "int";
  required: boolean;
  options?: string[];
  min?: number;
  max?: number;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  unit?: string;
  help?: string;
}

export interface CatalogItem {
  id: string;
  title: string;
  description: string;
  fields: FieldSpec[];
  approval: {
    rule: "always" | "auto_if_equals" | "auto_if_at_most";
    field?: string;
    value?: string;
    max?: number;
  };
}

export interface Catalog {
  items: CatalogItem[];
}

/** A request as the API returns it (Request in the OpenAPI file). */
export interface PortalRequest {
  id: string;
  catalogItemId: string;
  title: string;
  fields: Record<string, unknown>;
  requester: Person;
  status: Status;
  jira: { key: string; pending: boolean };
  rundeck: { executionId: string; status: string };
  /** RFC 3339, UTC. */
  createdAt: string;
  updatedAt: string;
  startedAt?: string;
  finishedAt?: string;
}

/** One entry of a request's history or of the audit log (Event). */
export interface PortalEvent {
  requestId: string;
  /** Present on audit log entries only. */
  requestTitle?: string;
  seq: number;
  /** RFC 3339, UTC. */
  at: string;
  actor: Person;
  action: string;
  from: string;
  to: string;
  comment?: string;
  detail?: string;
}

export interface SuggestResult {
  /** Empty when nothing in the catalog matched. */
  catalogItemId: string;
  fields: Record<string, unknown>;
  /** From 0 to 1. */
  confidence: number;
  explanation: string;
  source: "claude" | "offline";
}

/** The body of every error answer (Error in the OpenAPI file). */
export interface ApiErrorBody {
  error: {
    code: ApiErrorCode;
    message: string;
    fields?: Record<string, FieldErrorCode>;
  };
}
