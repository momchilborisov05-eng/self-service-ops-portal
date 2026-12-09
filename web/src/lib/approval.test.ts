import { describe, expect, it } from "vitest";

import type { CatalogItem } from "../api/types";
import { catalogItem } from "../test/fixtures";
import { approvalHint } from "./approval";

describe("approvalHint", () => {
  it.each([
    { id: "access-request", hint: "Always needs approval." },
    {
      id: "restart-service",
      hint: "Needs approval unless Environment is staging.",
    },
    {
      id: "dev-environment",
      hint: "Needs approval when Lifetime is above 24 hours.",
    },
    { id: "rotate-secret", hint: "Always needs approval." },
  ])("$id: $hint", ({ id, hint }) => {
    expect(approvalHint(catalogItem(id))).toBe(hint);
  });

  it("leaves the unit out when the field has none", () => {
    const item: CatalogItem = {
      ...catalogItem("dev-environment"),
      fields: [
        { name: "ttl_hours", label: "Lifetime", type: "int", required: true },
      ],
    };

    expect(approvalHint(item)).toBe(
      "Needs approval when Lifetime is above 24.",
    );
  });

  it.each([
    {
      name: "auto_if_equals names a field the item does not have",
      approval: { rule: "auto_if_equals", field: "region", value: "eu" },
    },
    {
      name: "auto_if_equals has no value",
      approval: { rule: "auto_if_equals", field: "environment" },
    },
    {
      name: "auto_if_equals has no field",
      approval: { rule: "auto_if_equals", value: "staging" },
    },
    {
      name: "auto_if_at_most names a field the item does not have",
      approval: { rule: "auto_if_at_most", field: "ttl_hours", max: 24 },
    },
    {
      name: "auto_if_at_most has no max",
      approval: { rule: "auto_if_at_most", field: "environment" },
    },
  ] satisfies { name: string; approval: CatalogItem["approval"] }[])(
    "falls back to \"Needs approval.\" when $name",
    ({ approval }) => {
      const item: CatalogItem = { ...catalogItem("restart-service"), approval };

      expect(approvalHint(item)).toBe("Needs approval.");
    },
  );
});
