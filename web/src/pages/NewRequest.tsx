import { useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";

import type { ApiError } from "../api/client";
import { useCatalog, useSubmitRequest } from "../api/hooks";
import type { CatalogItem, FieldErrorCode } from "../api/types";
import { Alert } from "../components/Alert";
import { DynamicForm } from "../components/DynamicForm";
import { approvalHint } from "../lib/approval";
import { readPrefill } from "../lib/prefill";
import { usePageTitle } from "../lib/usePageTitle";

const SAFE_TO_RETRY = "Try again; the same request is never created twice.";

/** The request body as text that is the same for the same fields in any order. */
function fingerprint(fields: Record<string, unknown>): string {
  return JSON.stringify(
    Object.keys(fields)
      .sort()
      .map((name) => [name, fields[name]]),
  );
}

/**
 * The API's field errors when every one of them belongs to a field of the
 * form. One key the form cannot show (the item itself, a field it does not
 * have) and the message goes above the button instead.
 */
function fieldErrorsOf(
  error: ApiError | null,
  item: CatalogItem,
): Record<string, FieldErrorCode> | undefined {
  if (error?.status !== 422 || !error.fields) {
    return undefined;
  }
  const names = Object.keys(error.fields);
  const known = names.every((name) =>
    item.fields.some((field) => field.name === name),
  );
  return names.length > 0 && known ? error.fields : undefined;
}

function formErrorOf(
  error: ApiError | null,
  item: CatalogItem,
): string | undefined {
  if (!error || error.status === 401 || fieldErrorsOf(error, item)) {
    // A 401 signs the user out: the sign-in page says why.
    return undefined;
  }
  if (error.status === 0) {
    return `Couldn't reach the server. ${SAFE_TO_RETRY}`;
  }
  if (error.code === "bad_response" || error.status >= 500) {
    return `Something went wrong on our side. ${SAFE_TO_RETRY}`;
  }
  return error.message;
}

function RequestForm({ item }: { item: CatalogItem }) {
  const location = useLocation();
  const navigate = useNavigate();
  const submit = useSubmitRequest();
  /** This form's Idempotency-Key, until the fields of a retry differ. */
  const [firstKey] = useState(() => crypto.randomUUID());
  /** The last request sent: its key is kept while the fields stay the same. */
  const sent = useRef<{ key: string; fields: string } | null>(null);
  /** Read once: later navigation state must not change a form in use. */
  const [initialValues] = useState(() => readPrefill(location.state, item));

  function handleSubmit(fields: Record<string, unknown>) {
    const print = fingerprint(fields);
    if (sent.current === null) {
      sent.current = { key: firstKey, fields: print };
    } else if (sent.current.fields !== print) {
      // The API answers a known key with the stored request and ignores the
      // new fields, so changed fields need a key of their own.
      sent.current = { key: crypto.randomUUID(), fields: print };
    }
    // The promise tells the form when it may submit again. A failure is
    // shown from submit.error, so it is not an error of this promise.
    return submit
      .mutateAsync({
        catalogItemId: item.id,
        fields,
        idempotencyKey: sent.current.key,
      })
      .then(
        (request) =>
          navigate(`/requests/${encodeURIComponent(request.id)}`, {
            replace: true,
          }),
        () => undefined,
      );
  }

  return (
    <DynamicForm
      item={item}
      initialValues={initialValues}
      serverErrors={fieldErrorsOf(submit.error, item)}
      formError={formErrorOf(submit.error, item)}
      // Still pending after a success: the form must take no second submit
      // in the moment before the request's page replaces it.
      pending={submit.isPending || submit.isSuccess}
      onSubmit={handleSubmit}
    />
  );
}

/** The form for one catalog item, by the id in the URL. */
export function NewRequest() {
  const { itemId } = useParams();
  const catalog = useCatalog();
  const item = catalog.data?.items.find((candidate) => candidate.id === itemId);
  usePageTitle(item?.title ?? "New request");

  if (item) {
    return (
      <section className="page page-form">
        <h1>{item.title}</h1>
        <p className="lead">{item.description}</p>
        <p className="hint">{approvalHint(item)}</p>
        <RequestForm key={item.id} item={item} />
      </section>
    );
  }

  return (
    <section className="page page-form">
      <h1>New request</h1>
      {catalog.isError ? (
        <Alert tone="danger">
          <p>Could not load the catalog.</p>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              void catalog.refetch();
            }}
          >
            Retry
          </button>
        </Alert>
      ) : catalog.data ? (
        <>
          <p className="lead">This catalog item doesn&apos;t exist.</p>
          <p>
            <Link to="/catalog">Back to the catalog</Link>
          </p>
        </>
      ) : (
        <div className="form" aria-busy="true">
          <p className="visually-hidden">Loading the form…</p>
          <div className="skeleton form-skeleton" />
          <div className="skeleton form-skeleton" />
          <div className="skeleton form-skeleton form-skeleton-tall" />
        </div>
      )}
    </section>
  );
}
