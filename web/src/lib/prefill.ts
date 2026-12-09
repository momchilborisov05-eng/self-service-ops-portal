import type { CatalogItem } from "../api/types";
import { isRecord } from "./guards";
import { trimSpace } from "./text";
import { validateFields } from "./validate";

// A suggestion's fields travel to the request form in router state, under
// the key "prefill" (the key "from" belongs to auth/returnTo.ts). They never
// go into the URL.

export interface PrefillState {
  prefill: { itemId: string; fields: Record<string, unknown> };
}

/** The router state for the link from a suggestion to the item's form. */
export function prefillState(
  itemId: string,
  fields: Record<string, unknown>,
): PrefillState {
  return { prefill: { itemId, fields } };
}

/**
 * The form's starting values from router state. The fields come from a
 * model, so nothing is trusted: only keys of this item are kept, and only
 * values that pass the item's own checks. Everything else is dropped.
 */
export function readPrefill(
  state: unknown,
  item: CatalogItem,
): Record<string, string> {
  const values: Record<string, string> = {};
  if (!isRecord(state) || !isRecord(state.prefill)) {
    return values;
  }
  const { itemId, fields } = state.prefill;
  if (itemId !== item.id || !isRecord(fields)) {
    return values;
  }

  for (const field of item.fields) {
    if (!Object.hasOwn(fields, field.name)) {
      continue;
    }
    const value = fields[field.name];
    const errors = validateFields(
      item,
      { [field.name]: value },
      { partial: true },
    );
    if (Object.keys(errors).length > 0) {
      continue;
    }
    if (typeof value === "number") {
      values[field.name] = String(value);
    } else if (typeof value === "string" && trimSpace(value) !== "") {
      values[field.name] = value;
    }
  }
  return values;
}
