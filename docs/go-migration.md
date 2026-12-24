# Go API migration

The Go service currently implements workspace-key reads for `GET /v1/monitors`, `GET /v1/monitors/:id`, and `GET /v1/monitors/:id/checks`. The Node service remains the deployed API and owns writes, dashboard sessions, passkeys, agent endpoints, admin, and the scheduler. Keep the Go command on a separate local listener during comparison.

## Migration order with stable consumers

| Move into Go | Compatibility requirement |
| --- | --- |
| API health and public status reads | Preserve `/health` status codes and heartbeat freshness, `/status/:slug` with its daily history, and the compact `/status/:slug/data` feed. The web app uses these endpoints to render public pages. |
| Workspace and feature routes | Port monitors, status settings and components, incidents, delivery history, and webhook management. Keep both `/v1/…` bearer access and `/app/api/…` session access, including their error shapes, pagination, and workspace limits. The current Go reads cover only the bearer path. |
| Agent intake and heartbeat | Preserve the installer response, one-time claim behavior, report payloads, heartbeat URL format, status codes, and existing credentials. The Linux agent is already Go and can use the same API contract. |
| Scheduler and delivery network transport | Port monitoring probes, lease-fenced check completion, incident transitions, and delivery sending. Preserve `/internal/tick`, webhook delivery IDs and retry behavior, egress policy, and the existing Supabase cron job. Enable only one production scheduler at cutover. |
| Passkeys, sessions, and God Mode | Preserve the browser origin and RP ID, existing credentials and sessions, session cookies, admin redirects, visit expiry, and audit behavior. Verify with credentials and sessions created by the Node implementation. |

Begin with public status and health reads, then port the dashboard session bridge alongside the workspace routes. Keep existing Go and Node tests as a shared acceptance baseline. The consumer-facing rollout requires no changes to the frontend, agent, routing aliases, or Supabase configuration if those contracts pass. The production API deployment still needs its own Go build and entry point change.

## Code boundaries

- `cmd/api-go` owns process startup, HTTP timeouts, and graceful shutdown.
- `internal/monitorapi` owns the HTTP contract and the typed monitor read interface. It derives the workspace from the bearer credential.
- `internal/postgres` implements that interface against the existing schema. It uses a shared pool with five connections per process, verified TLS, and the extended query protocol without cached prepared statements for transaction poolers.

A single bounded, read-only repeatable-read transaction covers workspace authorization and the associated data reads. This gives history reads one snapshot across authorization, monitor existence, and check rows. The scope is restricted by workspace in every query. Rotate and revoke keys through the existing API. New reads resolve the key again on their next transaction.

The monitor list projects only API fields and uses one SQL statement for optional recent samples. The lateral lookup uses the existing `(workspace, monitor, time DESC)` check index and is bounded by the public query limit. History retains the exclusive millisecond cursor, newest-first ordering, null fields, and JSON array shape. The baseline can contain checks with equal timestamps. A stable tie-breaker would require a separately reviewed cursor change.

## Event-driven writes and scheduling

`internal/outbox` runs a bounded dispatch batch through an injected sender and uses PostgreSQL claims and fenced completions from `internal/postgres`. Integration coverage exercises concurrent claims, expired-lease reclamation, stale completion rejection, persisted retries, and stable delivery IDs. The Go HTTP command does not start the dispatcher. The production transport and scheduler remain on Node until their compatibility checks pass.


The current Postgres schema already implements a transactional outbox. Keep it as the source of durable webhook delivery work. Port check completion, incident transitions, and outbox insertion together. The transaction must lock the scoped monitor row, reject an obsolete lease, write the sample and current state, and insert any resulting incident and delivery work before commit. Sending HTTP webhooks belongs after the claim transaction commits.

Keep claim batches bounded and use the existing `FOR UPDATE SKIP LOCKED` and lease-expiry rules. Fence completion with the claimed lease, and keep delivery IDs stable across retries. Delivery is at least once. A worker can send a webhook and fail before recording completion, so receivers can deduplicate using the delivery ID. Preserve current limits, retry timing, and heartbeat semantics in the port.

The current cron endpoint can be invoked concurrently or on cold workers. Preserve database fencing for claims. Measure claim age, outbox age, pool wait, and cron duration with production-shaped staging data before tuning. The Node worker keeps some maintenance timestamps in memory, so instance churn can rerun housekeeping. A later change can measure that load and move cadence coordination into PostgreSQL if needed.

## Verify the slice

Run `go test -race ./...`, `go vet ./...`, and `npm test`. Build with `go build -o /tmp/cockblock-api-go ./cmd/api-go`.

Set the same disposable database environment for `go test -race ./internal/postgres` to exercise live outbox behavior. For a database-backed comparison, create a disposable local PostgreSQL database named `cockblock_go_test…`, apply the existing migrations, and configure the same verified TLS and runtime grants used by the Node app. Set `OVERLINE_GO_TEST_DATABASE_URL` and `OVERLINE_DATABASE_CA` in the test process. Run `node scripts/verify-go-contract.mjs /tmp/cockblock-api-go`. The harness creates two temporary workspace fixtures, compares both implementations, and removes the fixtures. It requires a loopback database URL and uses temporary listener ports.

## Production compatibility gate

Before switching production, port the remaining HTTP and worker behavior and verify both bearer and browser-session routes. Exercise registration and sign-in with existing credentials, workspace switches, admin visits, installer and agent report flows, public status data, heartbeat expiry, delivery retries, and the protected scheduler tick. Verify tenant isolation and transaction rollback against PostgreSQL.

Keep the same Vercel project, production domains, API routes, browser origin, Supabase database and scheduler. Once parity passes, change the API repo's Vercel preset and Go entry point together. Test in an isolated Vercel candidate, including the existing migration validation and production-only migrator gate. Promote the Go build under the existing alias after those checks. Retain the previous Node deployment for rollback and keep one active scheduler.
