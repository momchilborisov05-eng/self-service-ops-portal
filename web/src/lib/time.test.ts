import { describe, expect, it } from "vitest";

import { formatTime } from "./time";

describe("formatTime", () => {
  it.each([
    ["2026-12-09T10:00:00Z", "9 Dec 2026, 10:00 UTC"],
    ["2026-12-09T10:00:00.123456789Z", "9 Dec 2026, 10:00 UTC"],
    // Another offset is shown in UTC, on the UTC day.
    ["2026-01-05T23:59:30+02:00", "5 Jan 2026, 21:59 UTC"],
    ["2026-07-01T00:30:00+03:00", "30 Jun 2026, 21:30 UTC"],
  ])("writes %s as %s", (iso, text) => {
    expect(formatTime(iso)).toBe(text);
  });

  it.each(["", "yesterday", "2026-13-45T99:00:00Z"])(
    "returns the unreadable value %j as it is",
    (value) => {
      expect(formatTime(value)).toBe(value);
    },
  );
});
