# Self-Service Ops Portal

A portal where employees ask for routine ops work (access, a service restart, a dev environment, a secret rotation), the right people approve it, and Rundeck does it. Every request is mirrored to a Jira Service Management ticket and kept in an audit trail.

Phase 1 of 3: Go API, React app, Jira SM and Rundeck clients, OIDC/RBAC and the AI suggestion run locally. AWS (Terraform) and Kubernetes come in phases 2 and 3. Nothing is deployed.

Northwind, the company in the demo data, is fictional. The sign-in server, the Jira service and the Rundeck service in this repository are local fakes, written from the public API documentation. The clients have not been run against a real Jira or a real Rundeck. The live Claude suggestion call and the web app's OIDC redirect sign-in mode have never been run against the real services either. Only the offline suggester and the demo sign-in are exercised.

## Why

Ops teams answer the same few requests all day: "give me read access to the CRM", "restart checkout-api in staging". Each one needs a ticket, a decision, a person with the right rights and a record that it happened. This project does that in one flow, so the requester sees the status, the approver sees only what needs a decision, and the ticket and the audit trail stay in step without anyone copying text between systems.

## What it does

- A catalog of four request types (`catalog/catalog.json`), each with its fields, an approval rule and its Jira and Rundeck mapping.
- A request goes `submitted`, then `pending_approval` or straight to `approved`, then `running`, then `succeeded` or `failed`. It can also end as `rejected` or `cancelled`.
- Three roles from the sign-in token: requester, approver (`approvers` group) and admin (`admins` group).
- A suggestion box: type what you need in plain words and the form is pre-filled. It uses Claude when an API key is set and an offline matcher otherwise.
- A poller that starts approved requests, follows the Rundeck run, retries Jira updates and fails requests that would otherwise be stuck.

## Screenshots

![Catalog page in the light theme, with an offline suggestion for a service restart](examples/screenshots/catalog-1280-light.png)

![Request detail page in the dark theme: a succeeded restart with its Jira key, Rundeck execution and timeline](examples/screenshots/request-detail-1280-dark.png)

![Approvals page in the light theme, signed in as the approver, with three requests waiting](examples/screenshots/approvals-1280-light.png)

All 20 files (5 pages, 1280 and 390 px wide, light and dark) are in [examples/screenshots](examples/screenshots). `npm run screenshots` in `web/` takes them again from the running dev stack.

## Requirement map

| Requirement | Where it lives |
|---|---|
| Go | `internal/` (domain in `internal/requests`, HTTP in `internal/httpapi`, standard library only for routing), `cmd/api`, `cmd/devstack` |
| React + TypeScript | `web/src` (pages in `web/src/pages`, API client in `web/src/api`, shared validation in `web/src/lib/validate.ts`) |
| OIDC sign-in | `internal/auth/verifier.go`, local issuer in `internal/devidp`, browser side in `web/src/auth`; token expiry test `TestExpiredToken401` in `internal/httpapi/handlers_test.go`, `web/src/pages/SessionExpiry.test.tsx` |
| RBAC | `internal/policy/policy.go` (who can view, decide, cancel, read the audit), `web/src/auth/RequireRole.tsx` |
| Jira Service Management REST | `internal/jira/client.go`, local fake `internal/jira/jirafake`, retry queue (outbox) in `internal/requests/service.go` |
| Rundeck REST | `internal/rundeck/client.go`, local fake `internal/rundeck/rundeckfake`, run handling and poller passes in `internal/requests/run.go`, loop in `internal/worker/poller.go` |
| AI suggestion with offline fallback | `internal/suggest` (`claude.go`, `offline.go`, `eval.go`), labeled cases in `eval/suggest_cases.jsonl`, runner `cmd/eval` |
| Idempotency and conditional writes | `Idempotency-Key` handling in `internal/httpapi/handlers.go`, conditional status change in `internal/requests/store.go` (`Transition`), contract tests in `internal/store/storetest`, `TestIdempotencyKeyPerUser` |
| API description | `api/openapi.yaml`, checked against the routes by `internal/httpapi/openapi_test.go` |
| Tests | Go tests next to the code, web tests in `web/src`, shared validation cases in `testdata/field_cases.json`, end-to-end smoke test `internal/smoke` |
| CI | `.github/workflows/ci.yml`: gofmt, vet, staticcheck, race tests with coverage, govulncheck, then web typecheck, lint, tests and build |
| Runbooks | `docs/runbooks/rundeck-job-failed.md`, `docs/runbooks/rotate-jira-token.md` |

## One request

```mermaid
flowchart LR
    U[React app] -->|POST /api/requests with token| A[Go API: verify token, check role]
    A -->|save request| S[(Store)]
    A -->|queue Jira update| O[Jira outbox]
    A -->|conditional write approved to running| S
    A -->|start job| R[Rundeck]
    P[Poller] -->|execution status| R
    P -->|finish or fail request| S
    P -->|send queued updates, retry with backoff| J[Jira Service Management]
    O --> P
```

In phase 1 the store is in memory, so data is gone when the API stops. The store is an interface (`requests.Store`) with a shared contract test, so another store can be added later.

## Run it locally (no Docker)

You need Go 1.27 and Node 24.

```
go run ./cmd/devstack
```

This starts the sign-in server (port 9000), the Jira fake (9100), the Rundeck fake (9200) and the API (8080), and submits a few demo requests. Then, in a second terminal:

```
cd web
npm install
npm run dev
```

Open http://localhost:5173 and pick a demo user:

| User | Name | Role |
|---|---|---|
| `alice` | Alice Petrova | requester |
| `bob` | Bob Ivanov | approver (`approvers`) |
| `carol` | Carol Dimitrova | admin (`admins`) |

Without `ANTHROPIC_API_KEY` the suggestion box uses the offline matcher. With a key in the environment of `devstack` it asks Claude and falls back to the offline matcher if the call fails. `.env.example` lists every setting the API reads, with local values.

With the dev stack running, `go run ./cmd/smoke` runs the three smoke scenarios against it.

## Tests

Measured on 2026-12-09:

- Go: 539 passing tests (`go test ./... -v`, counting every `--- PASS` line, subtests included).
- Web: 644 passing tests in 33 files (`npm test`, Vitest).

CI runs the Go tests with the race detector and a coverage summary, plus `go vet`, `staticcheck` and `govulncheck`. The web job runs typecheck, lint, tests and the build. CI never calls Claude and has no API key.

## AI suggestion

`internal/suggest` turns free text into a catalog item and field values. Claude answers when a key is set. The offline matcher (keywords and patterns, no network) answers when there is no key or the call fails, so the form always works.

Run the offline check with `go run ./cmd/eval`. The result on 2026-12-09, on a 30-case demo set (eval/suggest_cases.jsonl):

- Right catalog item: 20 of 30 (66.7%).
- Right field values: 37 of 61 (60.7%).

The offline matcher is a fallback, and these numbers show it. They describe the demo set only and say nothing about real traffic. `go run ./cmd/eval -live` runs the same cases against Claude when `ANTHROPIC_API_KEY` is set. No live result is published here.

## API docs used

- Jira Service Management Cloud REST API (OpenAPI): https://dac-static.atlassian.com/cloud/jira/service-desk/swagger.v3.json
- Rundeck API: https://docs.rundeck.com/docs/api/rundeck-api.html

## Runbooks

- [A request failed after approval](docs/runbooks/rundeck-job-failed.md)
- [Rotate the Jira API token](docs/runbooks/rotate-jira-token.md)

## License

MIT. See [LICENSE](LICENSE).
