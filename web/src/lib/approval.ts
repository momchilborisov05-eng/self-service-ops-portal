import type { CatalogItem } from "../api/types";

const FALLBACK = "Needs approval.";

/**
 * One sentence that tells the user when a request for this item waits for an
 * approver. It reads the item's approval rule; the API applies the rule.
 */
export function approvalHint(item: CatalogItem): string {
  const { rule, field: fieldName, value, max } = item.approval;
  if (rule === "always") {
    return "Always needs approval.";
  }
  const field = item.fields.find((candidate) => candidate.name === fieldName);
  if (!field) {
    return FALLBACK;
  }
  if (rule === "auto_if_equals") {
    return value === undefined
      ? FALLBACK
      : `Needs approval unless ${field.label} is ${value}.`;
  }
  if (max === undefined) {
    return FALLBACK;
  }
  const limit = field.unit ? `${String(max)} ${field.unit}` : String(max);
  return `Needs approval when ${field.label} is above ${limit}.`;
}
