import type { ReactNode } from "react";

import { Icon } from "./Icon";

/**
 * A message in a live region. A warning is announced politely
 * (role="status"), a failure at once (role="alert").
 */
export function Alert({
  tone,
  children,
}: {
  tone: "warning" | "danger";
  children: ReactNode;
}) {
  return (
    <div
      className={tone === "danger" ? "alert alert-danger" : "alert alert-warning"}
      role={tone === "danger" ? "alert" : "status"}
    >
      <Icon name={tone === "danger" ? "error" : "warning"} className="alert-icon" />
      <div className="alert-body">{children}</div>
    </div>
  );
}
