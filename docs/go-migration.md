# Go service and cutover checks

The PostgreSQL HTTP service and worker share a bounded pgx pool and the existing schema. The single API entry point in `main.go` calls `internal/service.Main`. The browser origin, workspace keys, agent token hashes, public page URLs, Cron URL and owner function stay in place.

## Request boundaries

- `internal/service` resolves workspace keys, dispatches browser requests, protects scheduled endpoints and serves the bundled installer.
- `internal/identity` handles passkeys, sessions, membership, workspace changes and audited admin access. Preserve the browser RP ID, challenge consumption, user verification, counters and visit expiry. Use go-webauthn v0.18.2 with Go 1.27.5 for all ceremonies, including stored ML-DSA-44 assertions. Continue requiring browser origins, user presence and verification. Keep the signature policy at its strict default.
- `internal/features` owns monitor, status, incident and webhook routes for the authorized workspace. `internal/monitorapi` and `internal/postgres` implement monitor reads. `internal/publicapi` serves readiness, public pages and heartbeat ingestion.
- `internal/agents` enforces the enrollment deadline, quotas and reporting cadence. Keep all operating systems compatible and exclude private targets from storage.
- `internal/worker` claims bounded work. Check completion requires a valid lease and commits state, incidents and queued notifications together. `internal/outbox` preserves delivery IDs across retries. `internal/network` validates the destination and resolved addresses and pins the connection. Redirects are never followed.

## Verification

For a complete disposable database run use `bash scripts/test-postgres.sh` with Docker and OpenSSL 3. The manual setup below is for debugging individual packages.

Use Go 1.27.5. Run from the backend root. The SQL tests skip when their connection settings are absent.

~~~sh
go vet ./...
go test -race -count=1 -p 1 ./...
VERCEL_ENV=preview VERCEL_OUTPUT_FILE=/tmp/cockblock-api-go go run -buildvcs=false ./cmd/build
~~~

For integration tests use a disposable loopback TLS PostgreSQL database named cockblock_go_test with migrations 001–008. Create overline_runtime, apply the grants and permissions block from supabase/pilot.sql, then apply supabase/setup-migrator.sql with an empty release ledger. Use temporary local passwords. Omit hosted Vault and Cron. Set OVERLINE_DATABASE_CA to the test CA. Set OVERLINE_GO_TEST_DATABASE_URL to the restricted role URL, TEST_ADMIN_URL to the local fixture administrator and TEST_MIGRATOR_URL to the local overline_migrator login on 127.0.0.1. Use the same disposable database for all three. Never share credentials with previews.

The build package tests apply and recheck post-baseline migrations on this disposable database before the feature tests. For a focused package run, first run `go test -count=1 ./cmd/build` with the fixture variables. Run the suite above and then run the following command alone on the empty test database. This test schedules work across tenants.

    OVERLINE_GO_TEST_WORKER_ONLY=1 go test -race -count=1 ./internal/worker

Run `go test ./internal/identity -run TestStoredMLDSA44Assertion` for the standalone legacy credential fixture. It checks the saved COSE format, origin, relying party, challenge, user verification, presence and signature handling. Also rehearse sign-in, backup registration, cancellation and sign-in using the backup in a disposable browser workspace.

The suite checks 39 normalized feature responses and status codes, passkey registration and login with a synthetic ES256 credential, admin access, key rotation, agent claims, reporting and revocation, public visibility, worker leases and migration rollback. Webhook tests use synthetic transports. For deployment verification see [the operator guide](../DEPLOY.md).

## Deployment and rollback

The Vercel Go build compiles the Linux server and embeds the signed install.sh from the [agent release](https://github.com/shady-labs/downbad-agent/releases/tag/v1.3.1). Verify the release signature and each SHA-256 entry. Compare the script with the tagged module output before replacing the three files in internal/service/agentrelease and updating the expected tag and digest test. The agent release owns its Docker build toolchain. Run `go mod verify` and compare the served /install.sh with the reviewed release. Exercise claim and report tests against the local fixture before deployment. `go run -buildvcs=false ./cmd/build` runs the existing guarded migration hook after compilation. Production runs the compiled server with `--check-runtime` to verify the configured origin, verified TLS and role privileges without starting a worker or modifying data. Any failure blocks promotion. A preview without an isolated database serves discovery and the installer and returns 503 for database routes. Never copy production credentials into a preview.

Keep a single Supabase Cron posting to the same protected endpoint every 30 seconds. Do not set `OVERLINE_LOCAL_WORKER` on Vercel. Verify the preview build and installer, then check the production Git SHA, migration log, runtime preflight, signed-out session, admin redirect, public status feed and health over at least 90 seconds. For a regression restore the previous ready API deployment using Vercel rollback. Preserve the existing database, pilot router and scheduler. See [release instructions](../RELEASING.md).
