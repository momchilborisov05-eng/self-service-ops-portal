# Runbook: a request failed after approval

Use this when a request ends in `failed` and the Rundeck job was supposed to do the work.

The portal never re-runs a failed job on its own. A failed request is final. The requester submits a new request once the cause is fixed.

## 1. Read the failure detail

Open the request (the detail page, or `GET /api/requests/{id}`) and look at the last event in the timeline. Its `detail` text says why the portal marked the request failed. Admins can also find it in the audit page (`GET /api/audit`).

The detail is one of these:

| Detail | What happened |
|---|---|
| `rundeck start failed: <error>` | The portal called Rundeck to start the job and the call was refused or failed. No execution id was recorded. After a timeout or a 5xx, Rundeck may still have started the job. |
| `start_timeout` | The request moved to `running`, but no execution id was saved within `START_TIMEOUT` (default 2 minutes). Most likely the API stopped between the status change and the Rundeck call. No execution id, and probably no job started. |
| `rundeck status: <s>` | Rundeck ran the job and ended it with status `<s>`: `failed`, `aborted`, `timedout` or `other`. |
| `run_timeout` | The run was still going, or Rundeck could not be asked about it, after `RUN_TIMEOUT` (default 1 hour). The portal gives up waiting. It does not stop the execution in Rundeck. |

## 2. Find the execution id

The request detail page shows it in the Rundeck row, as `Execution <id> (<status>)`. In the API it is `rundeck.executionId`. Requests that failed with `rundeck start failed` or `start_timeout` have no execution id, because none was recorded. That does not prove nothing ran in Rundeck: see the checks below.

In Rundeck, open the execution by that id (Activity page, or `GET /api/<version>/execution/<id>`) to see the log and the failing step.

## 3. What each cause means and what to do

- `rundeck start failed: <error>`: read the error text after the colon. A 401 or 403 means the Rundeck token (`RUNDECK_API_TOKEN`) is wrong or lacks the right to run the job. A 404 means the job id in `catalog/catalog.json` does not exist in Rundeck. A connection error or 5xx means Rundeck was unreachable or unhealthy. The portal retries only on 429, 503 and refused connections, and never retries a timeout, so a job is not started twice. For a timeout or a 5xx, first check the Rundeck Activity page for a run with the `request_id` option, because the job may have started even though the portal recorded no execution id; if one exists, the work may already be done and nobody should submit again. Fix the cause, then the requester submits again.
- `start_timeout`: check the API log around the request id for a restart or crash. In Rundeck, check the Activity page for a run with the request id option (`request_id`) before submitting again. If one ran, the work may already be done and a second request is not needed.
- `rundeck status: <s>`: the job itself failed. Read the execution log in Rundeck, fix the job or its input, and ask the requester to submit again.
- `run_timeout`: check the execution in Rundeck. If it is still running, let it finish or abort it there. The portal request stays `failed`. Do not submit again until the first run is stopped, or two runs may overlap.

## 4. After the fix

Tell the requester to submit a new request. The old one stays in the audit trail as it is. The normal Jira sync adds a status comment to the ticket of the failed request and applies its `Resolve` transition, so no manual change in Jira is needed.
