import { knownStatus } from "../lib/status";

/**
 * The status of a request as text on a tinted background. The text carries
 * the meaning; the colour only repeats it. An unknown status shows as it is.
 */
export function StatusChip({ status }: { status: string }) {
  const info = knownStatus(status);
  return (
    <span className={`chip chip-${info?.tone ?? "neutral"}`}>
      {info?.label ?? status}
    </span>
  );
}
