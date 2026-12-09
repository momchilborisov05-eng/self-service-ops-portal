import type { Status } from "../api/types";

export type Tone = "neutral" | "info" | "success" | "warning" | "danger";

/** How each status of a request is named and coloured. */
export const statusInfo: Record<Status, { label: string; tone: Tone }> = {
  submitted: { label: "Submitted", tone: "neutral" },
  pending_approval: { label: "Pending approval", tone: "warning" },
  approved: { label: "Approved", tone: "info" },
  running: { label: "Running", tone: "info" },
  succeeded: { label: "Succeeded", tone: "success" },
  failed: { label: "Failed", tone: "danger" },
  rejected: { label: "Rejected", tone: "danger" },
  cancelled: { label: "Cancelled", tone: "neutral" },
};

const actionLabels: Record<string, string> = {
  submitted: "Submitted",
  sent_for_approval: "Sent for approval",
  auto_approved: "Auto-approved",
  approved: "Approved",
  rejected: "Rejected",
  cancelled: "Cancelled",
  run_started: "Run started",
  succeeded: "Succeeded",
  failed: "Failed",
};

function own<T>(table: Record<string, T>, key: string): T | undefined {
  return Object.prototype.hasOwnProperty.call(table, key)
    ? table[key]
    : undefined;
}

/** The label and tone of a status, or undefined for one this app does not know. */
export function knownStatus(
  value: string,
): { label: string; tone: Tone } | undefined {
  return own(statusInfo, value);
}

/** The name of a status. A value this app does not know is returned as it is. */
export function statusLabel(value: string): string {
  return knownStatus(value)?.label ?? value;
}

/** The name of an event's action. An unknown action is returned as it is. */
export function actionLabel(action: string): string {
  return own(actionLabels, action) ?? action;
}

/** The status change of an event, in the raw values the audit log stores. */
export function changeText(from: string, to: string): string {
  return from === "" ? to : `${from} -> ${to}`;
}
