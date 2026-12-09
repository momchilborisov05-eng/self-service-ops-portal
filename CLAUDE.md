# CLAUDE.md

## What this is

Self-Service Ops Portal for the fictional company Northwind: a Go API and a React + TypeScript app. Employees request ops work, approvers decide, Rundeck runs the job, and Jira Service Management gets a mirrored ticket. Phase 1 of 3 runs locally. The sign-in server, Jira and Rundeck are local fakes. Nothing is deployed.

## Commands

Go (notes for local development on Windows PowerShell: put Go on PATH first; on Linux or macOS skip that):

- Format check: `gofmt -l (git ls-files --cached --others --exclude-standard -- '*.go')` prints nothing when clean
- `go vet ./...`
- `go test ./...` (add `-race` where cgo is available, as CI does on Linux; the Windows dev machine here has no cgo)
- `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`
- `go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...`
- `go run ./cmd/devstack` starts the sign-in server, both fakes, the API and the poller
- `go run ./cmd/smoke` runs the smoke scenarios against a running dev stack
- `go run ./cmd/eval` measures the offline suggestion on `eval/suggest_cases.jsonl`

Web (from `web/`; on Windows PowerShell call `npm.cmd` instead of `npm`):

- `npm install`, `npm run dev`
- `npm test`, `npm run typecheck`, `npm run lint`, `npm run build`

## Map

- `catalog/catalog.json`: the request types, fields, approval rules, Jira and Rundeck mapping
- `internal/requests`: domain: statuses, `Service`, the `Store`, `Ticketing` and `Runner` interfaces, poller passes
- `internal/policy`, `internal/auth`: approval rule, RBAC, token verification
- `internal/httpapi`: routes, handlers, middleware; `api/openapi.yaml` describes them
- `internal/jira`, `internal/rundeck` and their `*fake` packages: clients and local fakes
- `internal/store/memstore`, `internal/store/storetest`: in-memory store and the shared store contract tests
- `internal/suggest`: Claude suggester, offline matcher, eval runner
- `internal/config`, `internal/app`, `internal/worker`, `internal/devstack`, `internal/smoke`: wiring and local running
- `cmd/*`: thin `main.go` files
- `web/src`: `api`, `auth`, `lib`, `components`, `pages`, `styles`, `test`
- `testdata/field_cases.json`: validation cases shared by Go and TypeScript
- `docs/runbooks`: operations runbooks

## Rules

- Phase claims only. Say what runs today (phase 1, local). Never write "deployed on AWS" or claim Kubernetes or Terraform work that does not exist.
- The sign-in server, Jira and Rundeck are fakes. Do not say the clients were tested against the real services.
- Never log or print secrets: tokens, `Authorization` headers, API keys, the Jira, Rundeck and Anthropic values. Config logging shows secrets as `[redacted]`.
- No numbers in docs that were not measured by a command run for that change (test counts, eval accuracy). Label the eval as a 30-case demo set.
- CI never calls Claude and never has `ANTHROPIC_API_KEY`.
- Go dependencies are limited to go-oidc, go-jose and the Anthropic SDK. No web framework, no router library, no AWS SDK in phase 1.
- Non-idempotent outbound calls (Jira create and comment, Rundeck run) retry within one HTTP call only on 429, 503 and refused connections. Rundeck run is never repeated after that. Jira create and comment are delivered at least once: the outbox repeats the whole operation later, so a timeout after Jira accepted the call can leave a duplicate ticket or comment. A ticket lookup before re-create is phase 2 work.
- Request validation counts Unicode code points of the trimmed text, in Go and in TypeScript. Change `testdata/field_cases.json` when the rules change, so both sides keep agreeing.
- Before a commit, `go test ./...` and `npm test` must both be green.
- Plain English in docs, no em dashes, no marketing words.

## Definition of done

- `go test ./...` and `npm test` are green, with no warnings or stray output.
- `gofmt` prints nothing, `go vet`, `staticcheck` and `govulncheck` are clean, and `npm run typecheck`, `npm run lint` and `npm run build` pass.
- New behavior has a test that failed before the change.
- README, `.env.example` and `api/openapi.yaml` match the code, and every path and number in the README is real.
- CI is green on the pushed branch.
