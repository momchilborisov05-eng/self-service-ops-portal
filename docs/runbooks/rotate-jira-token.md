# Runbook: rotate the Jira API token

The API signs in to Jira Service Management with the account in `JIRA_EMAIL` and the token in `JIRA_API_TOKEN`. Rotate the token on a schedule, or at once if it may have leaked.

The portal is the source of truth for requests. Jira is a mirror. Updates for Jira (new ticket, comments, status changes) wait in a queue per request. A 401 from Jira is not treated as final, so those updates are retried with a backoff (30 seconds, doubled after each failure, at most 30 minutes). Nothing is lost while the old token is invalid.

Delivery to Jira is at least once. If a call times out after Jira already accepted it, the portal sends it again later, so an operator may find a duplicate ticket or a duplicate comment for one request. Close the duplicate by hand. A lookup before re-creating a ticket is planned for phase 2.

## Steps

1. Create a new token. Sign in to the Atlassian account that `JIRA_EMAIL` belongs to, open the account settings, go to Security, then API tokens, and create a token. Give it a name with the date. Copy it once. Do not paste it into chat, tickets or logs.
2. Put the new token in the place your environment keeps `JIRA_API_TOKEN` (the secret store, or the shell environment of the API process for a local run). Keep the old token active for now.
3. Restart the API so it reads the new value. The API never prints the token. The startup log shows `JIRA_API_TOKEN` as `[redacted]`.
4. Check that Jira updates drain. Create or approve a test request, then read it from the API with a bearer token and confirm `jira.pending` is `false`. For example, in PowerShell: `(Invoke-RestMethod -Uri http://localhost:8080/api/requests/<id> -Headers @{Authorization="Bearer $token"}).request.jira`, or with curl: `curl -s -H "Authorization: Bearer $TOKEN" http://localhost:8080/api/requests/<id>`. The request detail page cannot confirm the drain on its own: once a ticket exists it shows only the ticket key, even while updates are still queued (`jira.pending` is `true` until the queue is empty). Requests that waited during the change catch up on the next poller passes (every `POLL_INTERVAL`, default 5 seconds), as soon as their retry time has come. After a long outage a request can wait up to 30 minutes for its next attempt.
5. Revoke the old token in the Atlassian account settings.

## If something goes wrong

- Jira calls fail with 401 after the restart: the new token or `JIRA_EMAIL` is wrong. Fix the value and restart again. Queued updates stay queued and are sent later.
- Updates are dropped: the portal drops an update only when Jira rejects it for good (400, or 404 for a ticket that is gone, or a status name the request type does not have). A 401 or 403 is never dropped.
- Rotate again if the old token was exposed: skip step 5's delay and revoke it first. Jira updates pause and then catch up once the new token is in place.
