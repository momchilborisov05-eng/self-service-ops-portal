const format = new Intl.DateTimeFormat("en-GB", {
  dateStyle: "medium",
  timeStyle: "short",
  timeZone: "UTC",
});

/**
 * Writes an RFC 3339 time as "9 Dec 2026, 10:00 UTC". The API stores UTC and
 * the page shows UTC, so two people reading one audit log see the same text.
 * A value that is not a time is returned as it is.
 */
export function formatTime(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) {
    return iso;
  }
  return `${format.format(date)} UTC`;
}
