import { useId, useState } from "react";
import { Link } from "react-router";

import { useAllRequests, useMyRequests } from "../api/hooks";
import { Alert } from "../components/Alert";
import { StatusChip } from "../components/StatusChip";
import { useAuth } from "../auth/AuthProvider";
import { formatTime } from "../lib/time";
import { usePageTitle } from "../lib/usePageTitle";

/** The requests of the signed-in user. An admin can switch to every request. */
export function MyRequests() {
  usePageTitle("My requests");
  const { isAdmin } = useAuth();
  const [showAll, setShowAll] = useState(false);
  const everyone = isAdmin && showAll;
  const mine = useMyRequests();
  const all = useAllRequests(everyone);
  const list = everyone ? all : mine;
  const requests = list.data;
  const headingId = useId();

  return (
    <section className="page">
      <div className="page-head">
        <h1 id={headingId}>My requests</h1>
        {isAdmin ? (
          <button
            className="btn btn-secondary"
            type="button"
            aria-pressed={showAll}
            onClick={() => {
              setShowAll((shown) => !shown);
            }}
          >
            All requests
          </button>
        ) : null}
      </div>

      {requests === undefined && list.isError ? (
        <Alert tone="danger">
          <p>{list.error.message}</p>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              void list.refetch();
            }}
          >
            Try again
          </button>
        </Alert>
      ) : requests === undefined ? (
        <p role="status">Loading requests...</p>
      ) : requests.length === 0 ? (
        <p>No requests yet.</p>
      ) : (
        <div
          className="table-scroll"
          role="region"
          aria-labelledby={headingId}
          tabIndex={0}
        >
          <table className="data-table">
            <caption className="visually-hidden">
              {everyone ? "All requests" : "Your requests"}
            </caption>
            <thead>
              <tr>
                <th scope="col">Title</th>
                {everyone ? <th scope="col">Requester</th> : null}
                <th scope="col">Status</th>
                <th scope="col">Created</th>
              </tr>
            </thead>
            <tbody>
              {requests.map((request) => (
                <tr key={request.id}>
                  <td>
                    <Link to={`/requests/${encodeURIComponent(request.id)}`}>
                      {request.title}
                    </Link>
                  </td>
                  {everyone ? <td>{request.requester.name}</td> : null}
                  <td>
                    <StatusChip status={request.status} />
                  </td>
                  <td className="cell-time">
                    <time dateTime={request.createdAt}>
                      {formatTime(request.createdAt)}
                    </time>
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
