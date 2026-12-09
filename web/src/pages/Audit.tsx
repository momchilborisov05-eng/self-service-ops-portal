import { useId } from "react";
import { Link } from "react-router";

import { useAudit } from "../api/hooks";
import { Alert } from "../components/Alert";
import { actionLabel, changeText } from "../lib/status";
import { formatTime } from "../lib/time";
import { usePageTitle } from "../lib/usePageTitle";

/** The audit log: every status change of every request, newest first. */
export function Audit() {
  usePageTitle("Audit log");
  const audit = useAudit();
  const events = audit.data;
  const headingId = useId();

  return (
    <section className="page">
      <h1 id={headingId}>Audit log</h1>

      {events === undefined && audit.isError ? (
        <Alert tone="danger">
          <p>{audit.error.message}</p>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              void audit.refetch();
            }}
          >
            Try again
          </button>
        </Alert>
      ) : events === undefined ? (
        <p role="status">Loading the audit log...</p>
      ) : events.length === 0 ? (
        <p>No events yet.</p>
      ) : (
        <div
          className="table-scroll"
          role="region"
          aria-labelledby={headingId}
          tabIndex={0}
        >
          <table className="data-table">
            <caption className="visually-hidden">Audit events</caption>
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Actor</th>
                <th scope="col">Request</th>
                <th scope="col">Action</th>
                <th scope="col">Change</th>
              </tr>
            </thead>
            <tbody>
              {events.map((event) => (
                <tr key={`${event.requestId}/${String(event.seq)}`}>
                  <td className="cell-time">
                    <time dateTime={event.at}>{formatTime(event.at)}</time>
                  </td>
                  <td>{event.actor.name}</td>
                  <td>
                    <Link to={`/requests/${encodeURIComponent(event.requestId)}`}>
                      {event.requestTitle === undefined || event.requestTitle === ""
                        ? event.requestId
                        : event.requestTitle}
                    </Link>
                  </td>
                  <td>{actionLabel(event.action)}</td>
                  <td className="cell-change">
                    {changeText(event.from, event.to)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
