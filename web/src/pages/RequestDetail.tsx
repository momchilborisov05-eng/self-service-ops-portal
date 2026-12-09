import { useId, useState } from "react";
import { Link, useParams } from "react-router";

import type { ApiError } from "../api/client";
import {
  type RequestWithEvents,
  useCatalog,
  useDecision,
  useRequest,
} from "../api/hooks";
import type { CatalogItem, PortalRequest } from "../api/types";
import { useAuth } from "../auth/AuthProvider";
import { Alert } from "../components/Alert";
import { StatusChip } from "../components/StatusChip";
import { Timeline } from "../components/Timeline";
import { formatTime } from "../lib/time";
import { usePageTitle } from "../lib/usePageTitle";

const CHANGED =
  "This request changed before your action. The page now shows its current state.";

function valueText(value: unknown, unit: string | undefined): string {
  const text =
    typeof value === "string"
      ? value
      : typeof value === "number" || typeof value === "boolean"
        ? String(value)
        : JSON.stringify(value);
  return unit ? `${text} ${unit}` : text;
}

/**
 * The fields of a request as label and value. The ones its catalog item
 * lists come first, in the catalog's order and with its labels; any other
 * field follows under its raw name.
 */
function fieldRows(
  request: PortalRequest,
  item: CatalogItem | undefined,
): { name: string; label: string; value: string }[] {
  const rows: { name: string; label: string; value: string }[] = [];
  const listed = new Set<string>();
  for (const field of item?.fields ?? []) {
    if (Object.hasOwn(request.fields, field.name)) {
      listed.add(field.name);
      rows.push({
        name: field.name,
        label: field.label,
        value: valueText(request.fields[field.name], field.unit),
      });
    }
  }
  for (const [name, value] of Object.entries(request.fields)) {
    if (!listed.has(name)) {
      rows.push({ name, label: name, value: valueText(value, undefined) });
    }
  }
  return rows;
}

function jiraText(jira: PortalRequest["jira"]): string {
  if (jira.key !== "") {
    return jira.key;
  }
  return jira.pending ? "Jira ticket pending" : "No Jira ticket";
}

function rundeckText(rundeck: PortalRequest["rundeck"]): string {
  if (rundeck.executionId === "") {
    return "Not started";
  }
  return rundeck.status === ""
    ? `Execution ${rundeck.executionId}`
    : `Execution ${rundeck.executionId} (${rundeck.status})`;
}

function canCancel(status: string): boolean {
  return (
    status === "submitted" ||
    status === "pending_approval" ||
    status === "approved"
  );
}

function Loaded({ data }: { data: RequestWithEvents }) {
  const { request, events } = data;
  usePageTitle(request.title);
  const { session, isAdmin } = useAuth();
  const catalog = useCatalog();
  const decision = useDecision();
  const [problem, setProblem] = useState<ApiError | null>(null);
  const timelineId = useId();

  const item = catalog.data?.items.find(
    (candidate) => candidate.id === request.catalogItemId,
  );
  const rows = fieldRows(request, item);
  const mayCancel =
    (isAdmin || session?.sub === request.requester.sub) &&
    canCancel(request.status);

  return (
    <section className="page">
      <div className="page-head">
        <h1>{request.title}</h1>
        <StatusChip status={request.status} />
      </div>
      <p className="lead">
        Requested by {request.requester.name} on{" "}
        <time dateTime={request.createdAt}>{formatTime(request.createdAt)}</time>
      </p>

      {problem ? (
        problem.status === 409 ? (
          <Alert tone="warning">
            <p>{CHANGED}</p>
          </Alert>
        ) : (
          <Alert tone="danger">
            <p>{problem.message}</p>
          </Alert>
        )
      ) : null}

      {mayCancel ? (
        <p>
          <button
            className="btn btn-secondary"
            type="button"
            disabled={decision.isPending}
            onClick={() => {
              setProblem(null);
              decision.mutate(
                { id: request.id, action: "cancel" },
                { onError: setProblem },
              );
            }}
          >
            Cancel request
          </button>
        </p>
      ) : null}

      <div className="detail-grid">
        <div className="card">
          <h2 className="card-title">Details</h2>
          {rows.length === 0 ? (
            <p>This request has no fields.</p>
          ) : (
            <dl className="detail-list detail-fields">
              {rows.map((row) => (
                <div className="detail-row" key={row.name}>
                  <dt>{row.label}</dt>
                  <dd>{row.value}</dd>
                </div>
              ))}
            </dl>
          )}
        </div>
        <div className="card">
          <h2 className="card-title">Tracking</h2>
          <dl className="detail-list">
            <div className="detail-row">
              <dt>Jira</dt>
              <dd>{jiraText(request.jira)}</dd>
            </div>
            <div className="detail-row">
              <dt>Rundeck</dt>
              <dd>{rundeckText(request.rundeck)}</dd>
            </div>
          </dl>
        </div>
      </div>

      <h2 id={timelineId}>Timeline</h2>
      <Timeline events={events} labelledBy={timelineId} />
    </section>
  );
}

function Unloaded({ children }: { children: React.ReactNode }) {
  usePageTitle("Request");
  return (
    <section className="page">
      <h1>Request</h1>
      {children}
    </section>
  );
}

/** One request: its status, fields, tracking ids and history. */
export function RequestDetail() {
  const { id = "" } = useParams();
  const query = useRequest(id);

  if (query.data) {
    return <Loaded data={query.data} />;
  }
  if (query.isError) {
    return query.error.status === 404 ? (
      <Unloaded>
        <p>Request not found.</p>
        <p>
          <Link to="/requests">Back to my requests</Link>
        </p>
      </Unloaded>
    ) : (
      <Unloaded>
        <Alert tone="danger">
          <p>{query.error.message}</p>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              void query.refetch();
            }}
          >
            Try again
          </button>
        </Alert>
      </Unloaded>
    );
  }
  return (
    <Unloaded>
      <p role="status">Loading the request...</p>
    </Unloaded>
  );
}
