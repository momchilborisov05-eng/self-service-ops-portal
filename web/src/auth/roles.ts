// Group names are matched exactly and case-sensitively, as the API does.
// An admin who is not also an approver cannot see approvals.

const APPROVERS_GROUP = "approvers";
const ADMINS_GROUP = "admins";

export function isApprover(groups: readonly string[]): boolean {
  return groups.includes(APPROVERS_GROUP);
}

export function isAdmin(groups: readonly string[]): boolean {
  return groups.includes(ADMINS_GROUP);
}

export type RoleLabel = "Approver" | "Admin" | "Requester";

/** The role names shown next to a user: both when both, Requester when none. */
export function roleLabels(groups: readonly string[]): RoleLabel[] {
  const labels: RoleLabel[] = [];
  if (isApprover(groups)) {
    labels.push("Approver");
  }
  if (isAdmin(groups)) {
    labels.push("Admin");
  }
  return labels.length > 0 ? labels : ["Requester"];
}
