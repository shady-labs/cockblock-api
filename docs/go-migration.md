# Go service and cutover checks

The PostgreSQL HTTP service and worker share a bounded pgx pool and the existing schema. `main.go` and `cmd/api-go` both call `internal/service.Main`. The browser origin, workspace keys, agent token hashes, public page URLs, Cron URL and owner function stay in place. The Node application remains a compatibility reference and supports the separate SQLite workflow. Node also runs the build-time migration guard.

## Request boundaries

- `internal/service` resolves workspace keys, dispatches browser requests, protects scheduled endpoints and serves the bundled installer.
- `internal/identity` handles passkeys, sessions, membership, workspace changes and audited admin access. Preserve the browser RP ID, challenge consumption, user verification, counters and visit expiry. Use go-webauthn for ceremonies and CIRCL to verify existing ML-DSA-44 assertions.
- `internal/features` owns monitor, status, incident and webhook routes for the authorized workspace. `internal/monitorapi` and `internal/postgres` implement monitor reads. `internal/publicapi` serves readiness, public pages and heartbeat ingestion.
- `internal/agents` enforces the enrollment deadline, quotas and reporting cadence. Keep all operating systems compatible and exclude private targets from storage.
- `internal/worker` claims bounded work. Check completion requires a valid lease and commits state, incidents and queued notifications together. `internal/outbox` preserves delivery IDs across retries. `internal/network` validates the destination and resolved addresses and pins the connection. Redirects are never followed.

## Verification

Use Node 24, Go 1.25, Chrome and disposable TLS PostgreSQL databases named `cockblock_go_test…` on loopback. Apply migrations 001–008 in order and reproduce the restricted grants in `supabase/pilot.sql` without the hosted Cron or Vault setup. Set `OVERLINE_GO_TEST_DATABASE_URL` for the restricted role and `OVERLINE_DATABASE_CA` for the test CA. Set `TEST_ADMIN_URL` for the same local database to seed synthetic admin fixtures. Keep the test secrets out of Git.

```sh
npm ci --ignore-scripts
npm test
go vet ./...
go test -race -count=1 ./...
go -C agent vet ./...
go -C agent test -race ./...
sh -n agent/install.sh
VERCEL_ENV=preview VERCEL_OUTPUT_FILE=/tmp/cockblock-api-go node scripts/build-go.mjs
node scripts/verify-go-contract.mjs /tmp/cockblock-api-go
OVERLINE_APP_ORIGIN=https://localhost:3443 OVERLINE_TICK_SECRET=local-only node scripts/verify-go-contract.mjs /tmp/cockblock-api-go
node scripts/verify-go-passkeys.mjs /tmp/cockblock-api-go
```

Run the two commands below **separately on empty test databases**. They can schedule work across every tenant. The agent script takes an optional local macOS agent binary as a second argument to capture a live sample with a temporary home. No login item is installed.

```sh
OVERLINE_GO_TEST_WORKER_ONLY=1 go test -race -count=1 ./internal/worker
node scripts/verify-go-agent.mjs /tmp/cockblock-api-go
```

The HTTP suite compares 35 cases and heartbeat writes in both cookie modes. The feature differential test compares 39 additional cases. Chrome exercises registration and login across releases, including in-flight challenges, session reuse, rejection of altered signatures, replay, logout and audited visits. Worker tests use simulated probes, DNS and senders. Check real scheduled execution after promotion.

## Deployment and rollback

The Vercel Go build compiles the Linux server and embeds the allowlisted agent installer. `scripts/build-go.mjs` runs the existing guarded migration hook after compilation. Production runs the compiled server with `--check-runtime` to verify the configured origin, verified TLS and role privileges without starting a worker or modifying data. Any failure blocks promotion. A preview without an isolated database serves discovery and the installer and returns 503 for database routes. Never copy production credentials into a preview.

Keep a single Supabase Cron posting to the same protected endpoint every 30 seconds. Do not set `OVERLINE_LOCAL_WORKER` on Vercel. Verify the preview build and installer, then check the production Git SHA, migration log, runtime preflight, signed-out session, admin redirect, public status feed and health over at least 90 seconds. For a regression restore the previous ready API deployment using Vercel rollback. Preserve the existing database, pilot router and scheduler. See [release instructions](../RELEASING.md).
