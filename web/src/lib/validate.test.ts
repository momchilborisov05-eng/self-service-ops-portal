import { describe, expect, it } from "vitest";

import fieldCasesJson from "../../../testdata/field_cases.json";
import type { CatalogItem, FieldErrorCode, FieldSpec } from "../api/types";
import { catalog, catalogItem } from "../test/fixtures";
import { isRecord } from "./guards";
import { errorMessage, validateFields } from "./validate";

// The cases of testdata/field_cases.json are shared with Go's
// TestSharedFieldCases: both sides must give the same answer for each one.

interface FieldCase {
  name: string;
  item: string;
  fields: Record<string, unknown>;
  errors: Record<string, unknown>;
  repeat?: { field: string; char: string; count: number };
  partial?: boolean;
}

function isRepeat(value: unknown): value is NonNullable<FieldCase["repeat"]> {
  return (
    isRecord(value) &&
    typeof value.field === "string" &&
    typeof value.char === "string" &&
    typeof value.count === "number"
  );
}

function isFieldCase(value: unknown): value is FieldCase {
  return (
    isRecord(value) &&
    typeof value.name === "string" &&
    typeof value.item === "string" &&
    isRecord(value.fields) &&
    isRecord(value.errors) &&
    (value.repeat === undefined || isRepeat(value.repeat)) &&
    (value.partial === undefined || typeof value.partial === "boolean")
  );
}

function readCases(raw: unknown): FieldCase[] {
  if (!isRecord(raw) || !Array.isArray(raw.cases)) {
    throw new Error("testdata/field_cases.json has no cases");
  }
  return raw.cases.map((entry: unknown, index) => {
    if (!isFieldCase(entry)) {
      throw new Error(
        `testdata/field_cases.json: case ${String(index)} has the wrong shape`,
      );
    }
    return entry;
  });
}

const cases = readCases(fieldCasesJson);

const accessRequest = catalogItem("access-request");

const patternFields = catalog.items.flatMap((item) =>
  item.fields
    .filter((field) => field.pattern !== undefined)
    .map((field) => ({
      where: `${item.id}.${field.name}`,
      pattern: field.pattern ?? "",
      help: field.help,
    })),
);

describe("validateFields against the shared field cases", () => {
  it("reads all 62 cases", () => {
    expect(cases.length).toBeGreaterThanOrEqual(62);
  });

  it.each(cases)("$name", (fieldCase) => {
    const fields = { ...fieldCase.fields };
    if (fieldCase.repeat) {
      const { field, char, count } = fieldCase.repeat;
      fields[field] = char.repeat(count);
    }

    expect(
      validateFields(catalogItem(fieldCase.item), fields, {
        partial: fieldCase.partial === true,
      }),
    ).toEqual(fieldCase.errors);
  });
});

describe("validateFields", () => {
  const valid = {
    application: "billing-db",
    role: "read",
    justification: "Quarterly audit of invoices",
    duration_days: 30,
  };

  it("accepts a valid set of fields", () => {
    expect(validateFields(accessRequest, valid)).toEqual({});
  });

  it("counts a key whose value is undefined as missing", () => {
    expect(
      validateFields(accessRequest, { ...valid, role: undefined }),
    ).toEqual({ role: "required" });
    expect(
      validateFields(
        accessRequest,
        { ...valid, role: undefined },
        { partial: true },
      ),
    ).toEqual({});
  });

  it("reports an own key named toString as unknown", () => {
    expect(
      validateFields(accessRequest, { ...valid, toString: "x" }),
    ).toEqual({ toString: "unknown" });
  });

  it("does not read a field's value from the prototype chain", () => {
    const item: CatalogItem = {
      ...accessRequest,
      fields: [
        { name: "toString", label: "To string", type: "text", required: true },
      ],
    };

    expect(validateFields(item, {})).toEqual({ toString: "required" });
  });

  it("skips a pattern that does not compile", () => {
    const item: CatalogItem = {
      ...accessRequest,
      fields: [
        {
          name: "code",
          label: "Code",
          type: "text",
          required: true,
          pattern: "(",
        },
      ],
    };

    expect(validateFields(item, { code: "anything" })).toEqual({});
  });

  it("does not let one use of a pattern change the next", () => {
    const item = catalogItem("dev-environment");
    const fields = { name: "feature-x", ttl_hours: 8, size: "S" };

    expect(validateFields(item, fields)).toEqual({});
    expect(validateFields(item, fields)).toEqual({});
  });
});

describe("the catalog's patterns", () => {
  it("has at least one field with a pattern", () => {
    expect(patternFields.length).toBeGreaterThan(0);
  });

  it.each(patternFields)("$where compiles with the u flag", ({ pattern }) => {
    expect(() => new RegExp(pattern, "u")).not.toThrow();
  });

  it.each(patternFields)("$where has help text for its format", ({ help }) => {
    expect(help).toEqual(expect.any(String));
    expect(help).not.toBe("");
  });
});

describe("errorMessage", () => {
  const field: FieldSpec = {
    name: "sample",
    label: "Sample",
    type: "text",
    required: true,
    min: 1,
    max: 90,
    minLength: 10,
    maxLength: 500,
    pattern: "^[a-z]+$",
  };

  const messages: { code: FieldErrorCode; message: string }[] = [
    { code: "required", message: "Required" },
    { code: "not_in_options", message: "Pick one of the options" },
    { code: "not_integer", message: "Whole number only" },
    { code: "too_small", message: "At least 1" },
    { code: "too_large", message: "At most 90" },
    { code: "too_short", message: "At least 10 characters" },
    { code: "too_long", message: "At most 500 characters" },
    { code: "pattern", message: "Doesn't match the required format" },
    { code: "not_text", message: "Text only" },
    { code: "unknown", message: "Unknown field" },
  ];

  it.each(messages)("$code reads \"$message\"", ({ code, message }) => {
    expect(errorMessage(code, field)).toBe(message);
  });

  it("still gives a message when the field has no limit to name", () => {
    const bare: FieldSpec = {
      name: "bare",
      label: "Bare",
      type: "int",
      required: true,
    };

    expect(errorMessage("too_small", bare)).toBe("Too small");
    expect(errorMessage("too_large", bare)).toBe("Too large");
    expect(errorMessage("too_short", bare)).toBe("Too short");
    expect(errorMessage("too_long", bare)).toBe("Too long");
  });
});
