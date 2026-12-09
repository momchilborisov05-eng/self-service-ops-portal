import { roleLabels } from "../auth/roles";
import type { RoleLabel } from "../auth/roles";

const BADGE_CLASS: Record<RoleLabel, string> = {
  Approver: "badge badge-info",
  Admin: "badge badge-accent",
  Requester: "badge",
};

/** The role names of a user as badges: Approver, Admin, both, or Requester. */
export function RoleBadges({ groups }: { groups: readonly string[] }) {
  return (
    <span className="badges">
      {roleLabels(groups).map((label) => (
        <span key={label} className={BADGE_CLASS[label]}>
          {label}
        </span>
      ))}
    </span>
  );
}
