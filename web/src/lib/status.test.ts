import { describe, expect, it } from "vitest";

import type { Status } from "../api/types";
import { actionLabel, changeText, statusInfo, statusLabel } from "./status";

describe("statusInfo", () => {
  it("gives every status its label and tone", () => {
    const expected: Record<Status, { label: string; tone: string }> = {
      submitted: { label: "Submitted", tone: "neutral" },
      pending_approval: { label: "Pending approval", tone: "warning" },
      approved: { label: "Approved", tone: "info" },
      running: { label: "Running", tone: "info" },
      succeeded: { label: "Succeeded", tone: "success" },
      failed: { label: "Failed", tone: "danger" },
      rejected: { label: "Rejected", tone: "danger" },
      cancelled: { label: "Cancelled", tone: "neutral" },
    };

    expect(statusInfo).toEqual(expected);
  });
});

describe("statusLabel", () => {
  it("names a known status", () => {
    expect(statusLabel("pending_approval")).toBe("Pending approval");
  });

  it.each(["on_hold", "", "toString", "constructor"])(
    "returns the unknown value %j as it is",
    (value) => {
      expect(statusLabel(value)).toBe(value);
    },
  );
});

describe("actionLabel", () => {
  it.each([
    ["submitted", "Submitted"],
    ["sent_for_approval", "Sent for approval"],
    ["auto_approved", "Auto-approved"],
    ["approved", "Approved"],
    ["rejected", "Rejected"],
    ["cancelled", "Cancelled"],
    ["run_started", "Run started"],
    ["succeeded", "Succeeded"],
    ["failed", "Failed"],
  ])("names %s as %s", (action, label) => {
    expect(actionLabel(action)).toBe(label);
  });

  it.each(["escalated", "", "valueOf"])(
    "returns the unknown action %j as it is",
    (action) => {
      expect(actionLabel(action)).toBe(action);
    },
  );
});

describe("changeText", () => {
  it("joins the raw statuses with an arrow", () => {
    expect(changeText("pending_approval", "approved")).toBe(
      "pending_approval -> approved",
    );
  });

  it("shows only the new status when there was none before", () => {
    expect(changeText("", "submitted")).toBe("submitted");
  });
});
