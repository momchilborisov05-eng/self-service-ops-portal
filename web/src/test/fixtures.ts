import catalogJson from "../../../catalog/catalog.json";
import type {
  Catalog,
  CatalogItem,
  FieldSpec,
  PortalEvent,
  PortalRequest,
} from "../api/types";
import type { Session } from "../auth/session";
import { isRecord, isStringArray } from "../lib/guards";

/** One of the dev token issuer's demo users. */
export interface DemoUserFixture {
  username: string;
  sub: string;
  name: string;
  email: string;
  groups: string[];
}

export const alice: DemoUserFixture = {
  username: "alice",
  sub: "u-alice",
  name: "Alice Petrova",
  email: "alice@northwind.example",
  groups: [],
};

export const bob: DemoUserFixture = {
  username: "bob",
  sub: "u-bob",
  name: "Bob Ivanov",
  email: "bob@northwind.example",
  groups: ["approvers"],
};

export const carol: DemoUserFixture = {
  username: "carol",
  sub: "u-carol",
  name: "Carol Dimitrova",
  email: "carol@northwind.example",
  groups: ["admins"],
};

export const demoUsers: DemoUserFixture[] = [alice, bob, carol];

/** The body the dev token issuer sends for GET /users. */
export const idpUsers = demoUsers.map(({ username, name, groups }) => ({
  username,
  name,
  groups,
}));

export const TOKEN_ISSUER = "http://127.0.0.1:9000";
export const TOKEN_AUDIENCE = "ops-portal";

export interface TokenOptions {
  /** Expiry in Unix seconds. Default: one hour from now, like the dev issuer. */
  exp?: number;
}

/** Unix seconds, this many seconds from now. A negative number is in the past. */
export function secondsFromNow(seconds: number): number {
  return Math.floor(Date.now() / 1000) + seconds;
}

function base64Url(text: string): string {
  let binary = "";
  for (const byte of new TextEncoder().encode(text)) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary)
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "");
}

/**
 * An unsigned JWT with this payload. The app never checks the signature (the
 * API does), so the third part stays empty.
 */
export function makeToken(payload: unknown): string {
  const header = base64Url(JSON.stringify({ alg: "none", typ: "JWT" }));
  return `${header}.${base64Url(JSON.stringify(payload))}.`;
}

/** A token with the claims the dev issuer writes, in the issuer's order. */
export function tokenFor(
  user: DemoUserFixture,
  options: TokenOptions = {},
): string {
  const exp = options.exp ?? secondsFromNow(3600);
  return makeToken({
    iss: TOKEN_ISSUER,
    sub: user.sub,
    aud: TOKEN_AUDIENCE,
    exp,
    iat: exp - 3600,
    name: user.name,
    email: user.email,
    preferred_username: user.username,
    groups: user.groups,
  });
}

/** The session the app holds after this user signs in with `tokenFor`. */
export function sessionFor(
  user: DemoUserFixture,
  options: TokenOptions = {},
): Session {
  const exp = options.exp ?? secondsFromNow(3600);
  return {
    token: tokenFor(user, { exp }),
    sub: user.sub,
    name: user.name,
    groups: [...user.groups],
    expiresAt: exp * 1000,
  };
}

/**
 * A request as POST /api/requests answers it: Alice's access request, waiting
 * for approval. Pass the keys a test needs to differ.
 */
export function portalRequest(
  overrides: Partial<PortalRequest> = {},
): PortalRequest {
  return {
    id: "r-1",
    catalogItemId: "access-request",
    title: "Access request: billing-db (read)",
    fields: {
      application: "billing-db",
      role: "read",
      justification: "Quarterly audit of invoices",
      duration_days: 30,
    },
    requester: { sub: alice.sub, name: alice.name },
    status: "pending_approval",
    jira: { key: "OPS-1", pending: false },
    rundeck: { executionId: "", status: "" },
    createdAt: "2026-12-09T10:00:00Z",
    updatedAt: "2026-12-09T10:00:00Z",
    ...overrides,
  };
}

/**
 * One entry of a request's history: Alice submitting r-1. Pass the keys a
 * test needs to differ.
 */
export function portalEvent(overrides: Partial<PortalEvent> = {}): PortalEvent {
  return {
    requestId: "r-1",
    seq: 1,
    at: "2026-12-09T10:00:00Z",
    actor: { sub: alice.sub, name: alice.name },
    action: "submitted",
    from: "",
    to: "submitted",
    ...overrides,
  };
}

function badCatalog(what: string): never {
  throw new Error(`catalog/catalog.json: ${what}`);
}

/** One field as GET /api/catalog sends it: the aliases are left out. */
function toPublicField(raw: unknown): FieldSpec {
  if (!isRecord(raw)) {
    return badCatalog("a field is not an object");
  }
  const { name, label, type, required } = raw;
  if (
    typeof name !== "string" ||
    typeof label !== "string" ||
    (type !== "enum" && type !== "text" && type !== "int") ||
    typeof required !== "boolean"
  ) {
    return badCatalog("a field has no name, label, type or required");
  }
  const field: FieldSpec = { name, label, type, required };
  if (isStringArray(raw.options)) {
    field.options = raw.options;
  }
  if (typeof raw.min === "number") {
    field.min = raw.min;
  }
  if (typeof raw.max === "number") {
    field.max = raw.max;
  }
  if (typeof raw.minLength === "number") {
    field.minLength = raw.minLength;
  }
  if (typeof raw.maxLength === "number") {
    field.maxLength = raw.maxLength;
  }
  if (typeof raw.pattern === "string") {
    field.pattern = raw.pattern;
  }
  if (typeof raw.unit === "string") {
    field.unit = raw.unit;
  }
  if (typeof raw.help === "string") {
    field.help = raw.help;
  }
  return field;
}

function toApproval(raw: unknown): CatalogItem["approval"] {
  if (!isRecord(raw)) {
    return badCatalog("an approval is not an object");
  }
  const { rule } = raw;
  if (
    rule !== "always" &&
    rule !== "auto_if_equals" &&
    rule !== "auto_if_at_most"
  ) {
    return badCatalog("an approval has an unknown rule");
  }
  const approval: CatalogItem["approval"] = { rule };
  if (typeof raw.field === "string") {
    approval.field = raw.field;
  }
  if (typeof raw.value === "string") {
    approval.value = raw.value;
  }
  if (typeof raw.max === "number") {
    approval.max = raw.max;
  }
  return approval;
}

/**
 * The body of GET /api/catalog for a catalog file: what Public() in
 * internal/catalog keeps. Keywords, aliases, the free-text field and the
 * Jira and Rundeck mapping never reach the browser.
 */
export function toPublicCatalog(raw: unknown): Catalog {
  if (!isRecord(raw) || !Array.isArray(raw.items)) {
    return badCatalog("no items");
  }
  return {
    items: raw.items.map((item: unknown): CatalogItem => {
      if (!isRecord(item)) {
        return badCatalog("an item is not an object");
      }
      const { id, title, description, fields } = item;
      if (
        typeof id !== "string" ||
        typeof title !== "string" ||
        typeof description !== "string" ||
        !Array.isArray(fields)
      ) {
        return badCatalog("an item has no id, title, description or fields");
      }
      return {
        id,
        title,
        description,
        fields: fields.map(toPublicField),
        approval: toApproval(item.approval),
      };
    }),
  };
}

/** The project's real catalog, as the API sends it. */
export const catalog: Catalog = toPublicCatalog(catalogJson);

/** One item of the real catalog. Throws for an id the catalog does not have. */
export function catalogItem(id: string): CatalogItem {
  const item = catalog.items.find((candidate) => candidate.id === id);
  if (!item) {
    throw new Error(`The catalog has no item "${id}".`);
  }
  return item;
}
