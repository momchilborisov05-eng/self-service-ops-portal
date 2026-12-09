import type { PortalEvent } from "../api/types";
import { actionLabel, changeText } from "../lib/status";
import { formatTime } from "../lib/time";

/** The history of one request, oldest first. */
export function Timeline({
  events,
  labelledBy,
}: {
  events: PortalEvent[];
  /** The id of the heading that names the list. */
  labelledBy?: string;
}) {
  const ordered = [...events].sort((a, b) => a.seq - b.seq);
  return (
    <ol className="timeline" aria-labelledby={labelledBy}>
      {ordered.map((event) => (
        <li className="timeline-item" key={event.seq}>
          <p className="timeline-meta">
            <time dateTime={event.at}>{formatTime(event.at)}</time>,{" "}
            <span>{event.actor.name}</span>
          </p>
          <p className="timeline-head">
            <span className="timeline-action">{actionLabel(event.action)}</span>{" "}
            <span className="timeline-change">
              {changeText(event.from, event.to)}
            </span>
          </p>
          {event.comment ? (
            <p className="timeline-note">{event.comment}</p>
          ) : null}
          {event.detail ? <p className="timeline-note">{event.detail}</p> : null}
        </li>
      ))}
    </ol>
  );
}
