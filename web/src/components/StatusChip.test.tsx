import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { StatusChip } from "./StatusChip";

describe("StatusChip", () => {
  it.each([
    ["submitted", "Submitted", "chip chip-neutral"],
    ["pending_approval", "Pending approval", "chip chip-warning"],
    ["approved", "Approved", "chip chip-info"],
    ["running", "Running", "chip chip-info"],
    ["succeeded", "Succeeded", "chip chip-success"],
    ["failed", "Failed", "chip chip-danger"],
    ["rejected", "Rejected", "chip chip-danger"],
    ["cancelled", "Cancelled", "chip chip-neutral"],
  ])("renders %s as the text %s", (status, label, className) => {
    render(<StatusChip status={status} />);

    const chip = screen.getByText(label);
    expect(chip.tagName).toBe("SPAN");
    expect(chip).toHaveClass(className, { exact: true });
  });

  it("renders an unknown value as its raw text, in the neutral tone", () => {
    render(<StatusChip status="on_hold" />);

    expect(screen.getByText("on_hold")).toHaveClass("chip chip-neutral", {
      exact: true,
    });
  });
});
