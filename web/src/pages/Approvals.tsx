import { useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router";

import type { ApiError } from "../api/client";
import { useApprovals, useDecision } from "../api/hooks";
import type { PortalRequest } from "../api/types";
import { Alert } from "../components/Alert";
import { codePointLength, trimSpace } from "../lib/text";
import { formatTime } from "../lib/time";
import { usePageTitle } from "../lib/usePageTitle";

const COMMENT_MAX = 500;
const COMMENT_REQUIRED = "A comment is required to reject.";
const COMMENT_TOO_LONG = "Use at most 500 characters.";

/** What is wrong with a rejection comment, or null when it can be sent. */
function commentProblem(comment: string): string | null {
  const trimmed = trimSpace(comment);
  if (trimmed === "") {
    return COMMENT_REQUIRED;
  }
  return codePointLength(trimmed) > COMMENT_MAX ? COMMENT_TOO_LONG : null;
}

function ApprovalRow({
  request,
  onConflict,
  onDecide,
}: {
  request: PortalRequest;
  onConflict: () => void;
  onDecide: () => void;
}) {
  const decision = useDecision();
  const [rejecting, setRejecting] = useState(false);
  const [comment, setComment] = useState("");
  const [commentError, setCommentError] = useState<string | null>(null);
  const [rowError, setRowError] = useState<string | null>(null);
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  const rejectRef = useRef<HTMLButtonElement>(null);
  const fieldId = useId();
  const errorId = `${fieldId}-error`;
  const formId = `${fieldId}-form`;
  const busy = decision.isPending || decision.isSuccess;
  const suffix = (
    <>
      {" "}
      <span className="visually-hidden">{request.title}</span>
    </>
  );

  useEffect(() => {
    if (rejecting) {
      fieldRef.current?.focus();
    }
  }, [rejecting]);

  function failed(error: ApiError) {
    if (error.status === 409) {
      onConflict();
      return;
    }
    const code = error.fields?.comment;
    if (error.status === 422 && (code === "required" || code === "too_long")) {
      setCommentError(code === "required" ? COMMENT_REQUIRED : COMMENT_TOO_LONG);
      fieldRef.current?.focus();
      return;
    }
    // One message for both actions: the API has one error for them.
    setRowError(
      error.code === "self_approval"
        ? "You can't approve your own request."
        : error.message,
    );
  }

  function decide(action: "approve" | "reject") {
    setRowError(null);
    onDecide();
    decision.mutate(
      { id: request.id, action, comment: action === "reject" ? comment : "" },
      {
        onError: (error) => {
          failed(error);
        },
      },
    );
  }

  return (
    <li className="card approval-row">
      <div className="approval-main">
        <div className="approval-what">
          <Link
            className="approval-title"
            to={`/requests/${encodeURIComponent(request.id)}`}
          >
            {request.title}
          </Link>
          <p className="hint">
            {request.requester.name},{" "}
            <time dateTime={request.createdAt}>
              {formatTime(request.createdAt)}
            </time>
          </p>
        </div>
        <div className="approval-actions">
          <button
            className="btn btn-primary"
            type="button"
            disabled={busy}
            onClick={() => {
              decide("approve");
            }}
          >
            Approve{suffix}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            ref={rejectRef}
            disabled={busy}
            aria-expanded={rejecting}
            aria-controls={rejecting ? formId : undefined}
            onClick={() => {
              setRejecting(true);
            }}
          >
            Reject{suffix}
          </button>
        </div>
      </div>

      {rejecting ? (
        <form
          className="approval-reject"
          id={formId}
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            const problem = commentProblem(comment);
            setCommentError(problem);
            if (problem) {
              fieldRef.current?.focus();
              return;
            }
            decide("reject");
          }}
        >
          <label className="field-label" htmlFor={fieldId}>
            Reason for rejecting{suffix}
          </label>
          <textarea
            className="control"
            id={fieldId}
            ref={fieldRef}
            rows={3}
            value={comment}
            aria-invalid={commentError ? true : undefined}
            aria-describedby={commentError ? errorId : undefined}
            onChange={(event) => {
              setComment(event.target.value);
              setCommentError(null);
            }}
          />
          {commentError ? (
            <p className="field-error" id={errorId}>
              {commentError}
            </p>
          ) : null}
          <div className="approval-actions">
            <button className="btn btn-primary" type="submit" disabled={busy}>
              Send rejection{suffix}
            </button>
            <button
              className="btn btn-ghost"
              type="button"
              disabled={busy}
              onClick={() => {
                setRejecting(false);
                setComment("");
                setCommentError(null);
                rejectRef.current?.focus();
              }}
            >
              Keep it{suffix}
            </button>
          </div>
        </form>
      ) : null}

      {rowError ? (
        <p className="field-error" role="alert">
          {rowError}
        </p>
      ) : null}
    </li>
  );
}

/** The requests that wait for an approver, each with Approve and Reject. */
export function Approvals() {
  usePageTitle("Approvals");
  const approvals = useApprovals();
  const requests = approvals.data;
  const [conflict, setConflict] = useState(false);
  const headingId = useId();

  return (
    <section className="page">
      <h1 id={headingId}>Approvals</h1>

      {conflict ? (
        <Alert tone="warning">
          <p>Someone else already decided this request.</p>
        </Alert>
      ) : null}

      {requests === undefined && approvals.isError ? (
        <Alert tone="danger">
          <p>{approvals.error.message}</p>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              void approvals.refetch();
            }}
          >
            Try again
          </button>
        </Alert>
      ) : requests === undefined ? (
        <p role="status">Loading approvals...</p>
      ) : requests.length === 0 ? (
        <p>Nothing is waiting for your approval.</p>
      ) : (
        <ul className="approval-list" aria-labelledby={headingId}>
          {requests.map((request) => (
            <ApprovalRow
              key={request.id}
              request={request}
              onConflict={() => {
                setConflict(true);
              }}
              onDecide={() => {
                setConflict(false);
              }}
            />
          ))}
        </ul>
      )}
    </section>
  );
}
