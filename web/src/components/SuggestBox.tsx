import { type SyntheticEvent, useId, useState } from "react";
import { Link } from "react-router";

import { useSuggest } from "../api/hooks";
import type { CatalogItem, SuggestResult } from "../api/types";
import { prefillState } from "../lib/prefill";
import { trimSpace } from "../lib/text";

const MAX_LENGTH = 2000;

/** The confidence (0 to 1 from the API) as a whole percent from 0 to 100. */
function percent(confidence: number): number {
  return Math.round(Math.min(Math.max(confidence, 0), 1) * 100);
}

function Suggestion({
  result,
  items,
}: {
  result: SuggestResult;
  items: CatalogItem[];
}) {
  const item = items.find(
    (candidate) => candidate.id === result.catalogItemId,
  );
  if (!item) {
    return (
      <p className="suggest-note">No catalog item matched. Pick one below.</p>
    );
  }
  return (
    <div className="suggest-result">
      <p className="suggest-meta">
        <span className="badge badge-accent">
          {result.source === "claude"
            ? "Claude suggestion"
            : "Offline suggestion"}
        </span>
        <span className="suggest-confidence">
          <span>{`${String(percent(result.confidence))}%`}</span> confidence
        </span>
      </p>
      <p className="suggest-title">{item.title}</p>
      {/* Model output: always rendered as text, never as markup. */}
      {result.explanation !== "" && <p>{result.explanation}</p>}
      <Link
        className="btn btn-primary"
        to={`/new/${encodeURIComponent(item.id)}`}
        state={prefillState(item.id, result.fields)}
      >
        Use this suggestion
      </Link>
    </div>
  );
}

/**
 * A description in plain words goes to the API, which suggests a catalog
 * item and values for its fields. The user checks them in the item's form.
 */
export function SuggestBox({ items }: { items: CatalogItem[] }) {
  const id = useId();
  const helpId = `${id}-help`;
  const [text, setText] = useState("");
  const suggest = useSuggest();
  const blocked = trimSpace(text) === "" || suggest.isPending;

  function handleSubmit(event: SyntheticEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!blocked) {
      suggest.mutate(text);
    }
  }

  return (
    <section className="card suggest">
      <form className="suggest-form" onSubmit={handleSubmit}>
        <div className="field">
          <label className="field-label" htmlFor={id}>
            Describe what you need
          </label>
          <p className="field-help" id={helpId}>
            Don&apos;t paste passwords or tokens here.
          </p>
          <textarea
            className="control"
            id={id}
            rows={3}
            maxLength={MAX_LENGTH}
            aria-describedby={helpId}
            value={text}
            onChange={(event) => {
              setText(event.target.value);
            }}
          />
        </div>
        <button className="btn btn-primary" type="submit" disabled={blocked}>
          {suggest.isPending ? "Suggesting…" : "Suggest"}
        </button>
      </form>
      <div className="suggest-live" aria-live="polite">
        {suggest.isError && (
          <p className="suggest-note">
            Couldn&apos;t get a suggestion. Try again, or pick an item below.
          </p>
        )}
        {suggest.data && <Suggestion result={suggest.data} items={items} />}
      </div>
    </section>
  );
}
