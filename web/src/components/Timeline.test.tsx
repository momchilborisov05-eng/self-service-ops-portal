import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { PortalEvent } from "../api/types";
import { bob, portalEvent } from "../test/fixtures";
import { Timeline } from "./Timeline";

const submitted = portalEvent();
const sent = portalEvent({
  seq: 2,
  at: "2026-12-09T10:00:01Z",
  action: "sent_for_approval",
  from: "submitted",
  to: "pending_approval",
});
const approved = portalEvent({
  seq: 3,
  at: "2026-12-09T10:05:00Z",
  actor: { sub: bob.sub, name: bob.name },
  action: "approved",
  from: "pending_approval",
  to: "approved",
  comment: "Looks fine <b>to me</b>",
});
const failed = portalEvent({
  seq: 4,
  at: "2026-12-09T10:07:00Z",
  actor: { sub: "system", name: "System" },
  action: "failed",
  from: "running",
  to: "failed",
  detail: "start_timeout",
});

function items(): HTMLElement[] {
  return within(screen.getByRole("list")).getAllByRole("listitem");
}

describe("Timeline", () => {
  it("shows the events in seq order, whatever order they arrive in", () => {
    const events: PortalEvent[] = [approved, submitted, failed, sent];
    render(<Timeline events={events} />);

    expect(screen.getByRole("list").tagName).toBe("OL");
    expect(items().map((item) => item.textContent)).toEqual([
      expect.stringContaining("Submitted"),
      expect.stringContaining("Sent for approval"),
      expect.stringContaining("Approved"),
      expect.stringContaining("Failed"),
    ]);
    // The list it was given keeps its order.
    expect(events.map((event) => event.seq)).toEqual([3, 1, 4, 2]);
  });

  it("shows the time, the actor, the action and the change of each event", () => {
    render(<Timeline events={[submitted, sent, approved]} />);
    const [first, , third] = items();
    if (!first || !third) {
      throw new Error("The timeline has fewer items than events.");
    }

    const time = within(third).getByText("9 Dec 2026, 10:05 UTC");
    expect(time.tagName).toBe("TIME");
    expect(time).toHaveAttribute("datetime", "2026-12-09T10:05:00Z");
    expect(within(third).getByText("Bob Ivanov")).toBeInTheDocument();
    expect(within(third).getByText("Approved")).toBeInTheDocument();
    expect(
      within(third).getByText("pending_approval -> approved"),
    ).toBeInTheDocument();

    // Time, actor, action, change: in that order.
    expect(third.textContent).toMatch(
      /9 Dec 2026, 10:05 UTC.*Bob Ivanov.*Approved.*pending_approval -> approved/,
    );

    expect(within(first).getByText("Alice Petrova")).toBeInTheDocument();
    // The first event has no status before it.
    expect(within(first).getByText("submitted")).toBeInTheDocument();
    expect(first).not.toHaveTextContent("->");
  });

  it("shows a comment and a detail as plain text", () => {
    render(<Timeline events={[approved, failed]} />);
    const [withComment, withDetail] = items();
    if (!withComment || !withDetail) {
      throw new Error("The timeline has fewer items than events.");
    }

    expect(
      within(withComment).getByText("Looks fine <b>to me</b>"),
    ).toBeInTheDocument();
    expect(withComment.querySelector("b")).toBeNull();
    expect(within(withDetail).getByText("start_timeout")).toBeInTheDocument();
  });

  it("shows an unknown action as its raw text", () => {
    render(
      <Timeline
        events={[portalEvent({ action: "escalated", from: "a", to: "b" })]}
      />,
    );

    expect(screen.getByText("escalated")).toBeInTheDocument();
    expect(screen.getByText("a -> b")).toBeInTheDocument();
  });
});
