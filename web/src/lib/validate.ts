import type { CatalogItem, FieldErrorCode, FieldSpec } from "../api/types";
import { codePointLength, trimSpace } from "./text";

// The browser's copy of internal/catalog/validate.go. Both sides run the
// cases of testdata/field_cases.json and must give the same answer for each.
// The API stays the authority: this copy only tells the user sooner.

const MAX_SAFE_INTEGER = 2 ** 53;

/** Compiled patterns by their text. Null for a pattern that does not compile. */
const patterns = new Map<string, RegExp | null>();

function compiled(pattern: string): RegExp | null {
  const known = patterns.get(pattern);
  if (known !== undefined) {
    return known;
  }
  let expression: RegExp | null;
  try {
    expression = new RegExp(pattern, "u");
  } catch {
    // The API refuses to load a catalog with such a pattern, so this cannot
    // come from a real catalog. Without the check the API still decides.
    expression = null;
  }
  patterns.set(pattern, expression);
  return expression;
}

/**
 * Missing, null, or (for text and enum fields) a string that is blank after
 * trimming. A blank string in an int field is not_integer instead.
 */
function isEmpty(value: unknown, type: FieldSpec["type"]): boolean {
  if (value === undefined || value === null) {
    return true;
  }
  return typeof value === "string" && type !== "int" && trimSpace(value) === "";
}

/** The first failing check of a non-empty value: type, range or length, pattern. */
function check(field: FieldSpec, value: unknown): FieldErrorCode | null {
  switch (field.type) {
    case "enum":
      return typeof value === "string" && (field.options ?? []).includes(value)
        ? null
        : "not_in_options";
    case "text": {
      if (typeof value !== "string") {
        return "not_text";
      }
      const text = trimSpace(value);
      const length = codePointLength(text);
      if (field.minLength !== undefined && length < field.minLength) {
        return "too_short";
      }
      if (field.maxLength !== undefined && length > field.maxLength) {
        return "too_long";
      }
      if (field.pattern !== undefined && field.pattern !== "") {
        const expression = compiled(field.pattern);
        if (expression && !expression.test(text)) {
          return "pattern";
        }
      }
      return null;
    }
    case "int":
      if (
        typeof value !== "number" ||
        !Number.isInteger(value) ||
        Math.abs(value) > MAX_SAFE_INTEGER
      ) {
        return "not_integer";
      }
      if (field.min !== undefined && value < field.min) {
        return "too_small";
      }
      if (field.max !== undefined && value > field.max) {
        return "too_large";
      }
      return null;
  }
}

/**
 * Checks `fields` against the item, as the API does. The result maps a field
 * name to its first error and is empty when everything is valid. With
 * `partial`, an empty required field is not an error: for values that are
 * still being filled in.
 */
export function validateFields(
  item: CatalogItem,
  fields: Record<string, unknown>,
  opts: { partial?: boolean } = {},
): Record<string, FieldErrorCode> {
  const errors: Record<string, FieldErrorCode> = {};
  const known = new Set<string>();

  for (const field of item.fields) {
    known.add(field.name);
    // Own keys only: a field named "toString" must not find the method.
    const value: unknown = Object.hasOwn(fields, field.name)
      ? fields[field.name]
      : undefined;
    if (isEmpty(value, field.type)) {
      if (field.required && opts.partial !== true) {
        errors[field.name] = "required";
      }
      continue;
    }
    const code = check(field, value);
    if (code) {
      errors[field.name] = code;
    }
  }

  for (const key of Object.keys(fields)) {
    if (!known.has(key)) {
      errors[key] = "unknown";
    }
  }
  return errors;
}

/** The text shown under a field for an error code. */
export function errorMessage(code: FieldErrorCode, field: FieldSpec): string {
  switch (code) {
    case "required":
      return "Required";
    case "not_in_options":
      return "Pick one of the options";
    case "not_integer":
      return "Whole number only";
    case "too_small":
      return field.min === undefined
        ? "Too small"
        : `At least ${String(field.min)}`;
    case "too_large":
      return field.max === undefined
        ? "Too large"
        : `At most ${String(field.max)}`;
    case "too_short":
      return field.minLength === undefined
        ? "Too short"
        : `At least ${String(field.minLength)} characters`;
    case "too_long":
      return field.maxLength === undefined
        ? "Too long"
        : `At most ${String(field.maxLength)} characters`;
    case "pattern":
      return "Doesn't match the required format";
    case "not_text":
      return "Text only";
    case "unknown":
      return "Unknown field";
  }
}
