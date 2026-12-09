import { describe, expect, it } from "vitest";

import { catalogItem } from "../test/fixtures";
import { prefillState, readPrefill } from "./prefill";

const restart = catalogItem("restart-service");
const access = catalogItem("access-request");

describe("prefillState and readPrefill", () => {
  it("carries a suggestion's fields to the form as strings", () => {
    const state = prefillState("access-request", {
      application: "crm",
      duration_days: 14,
      justification: "Audit of the customer list",
    });

    expect(readPrefill(state, access)).toEqual({
      application: "crm",
      duration_days: "14",
      justification: "Audit of the customer list",
    });
  });

  it("keeps the state under the key prefill", () => {
    expect(Object.keys(prefillState("restart-service", {}))).toEqual([
      "prefill",
    ]);
  });

  it("drops keys the item does not have", () => {
    const state = prefillState("restart-service", {
      service: "checkout-api",
      region: "eu",
      toString: "x",
    });

    expect(readPrefill(state, restart)).toEqual({ service: "checkout-api" });
  });

  it("drops values that fail the item's checks", () => {
    const state = prefillState("access-request", {
      application: "payroll",
      role: "Read",
      justification: "short",
      duration_days: 400,
    });

    expect(readPrefill(state, access)).toEqual({});
  });

  it("drops values of the wrong type and empty values", () => {
    const state = prefillState("access-request", {
      application: ["crm"],
      role: null,
      justification: "   ",
      duration_days: "30",
    });

    expect(readPrefill(state, access)).toEqual({});
  });

  it("gives nothing for the state of another item", () => {
    const state = prefillState("rotate-secret", { service: "checkout-api" });

    expect(readPrefill(state, restart)).toEqual({});
  });

  it.each([
    { name: "null", state: null },
    { name: "undefined", state: undefined },
    { name: "a string", state: "prefill" },
    { name: "the sign-in state", state: { from: "/catalog" } },
    { name: "a prefill that is not an object", state: { prefill: 3 } },
    {
      name: "a prefill without fields",
      state: { prefill: { itemId: "restart-service" } },
    },
    {
      name: "fields that are a list",
      state: { prefill: { itemId: "restart-service", fields: ["x"] } },
    },
  ])("gives nothing for $name", ({ state }) => {
    expect(readPrefill(state, restart)).toEqual({});
  });
});
