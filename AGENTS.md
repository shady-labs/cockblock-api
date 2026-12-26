# down bad API

## Sprint 4.9 setup

Keep the reviewed endpoint on the expiring machine request. No browser polling side effects or new bearer scopes. Verify the issuer, workspace, exact server, first sample and desktop service signal before creating or reusing a private monitor. Keep link creation atomic. Never attach a different target’s history after an edit. Test both arrival orders, quota changes, stale and denied approvals, reused checks, compatibility and existing-host recovery through the TLS fixture. See the [setup contract](docs/reliability.md#connect--monitor).

## Sprint 4.8 onboarding

Disambiguate an endpoint check, metrics on a named host, or both. Confirm remote execution on the intended host. Keep enrollment success tied to the exact approved server and an accepted sample. Preserve the [dashboard link contract](docs/reliability.md#monitor-and-server-links), workspace assertions, scoped admin audits and deletion rules. Never infer a link from a hostname, IP address or similar name. Keep associations out of bearer, MCP and public responses. Exercise isolation, replacement, cascade cleanup and prior API compatibility in the disposable database.

## Agent lifecycle

Keep version evidence on accepted reports, helper observations on the server token and desired policy on the signed-in dashboard. Never turn the policy into a command, URL or arbitrary release selector. Preserve headerless reporting, local updater opt-in for existing hosts and the existing server identity. Test token revocation, tenant boundaries, UTC windows and the previous API against the migrated schema. Deploy the compatible API before promoting release pins.

## Sprint 4.7 safeguards

Review [the quality contracts](docs/reliability.md) before changing monitor edits, server enrollment, webhook dispatch or backup passkeys. Maintain separate clocks for request generation, observation and cycle completion. Keep expired enrollment recovery fenced by workspace, ID, name, original ticket and empty history. Require independent review for changes to passkey verification. Keep one browser-only assertion path through go-webauthn, preserve required presence and user verification, and run TestStoredMLDSA44Assertion alongside the database-backed ES256 ceremonies. Rehearse the previous executable against the new migration before promotion.


Keep the CLI release candidate in `internal/cliinstall/VERSION` separate from the hosted installer pin in `SERVED_VERSION`. Promote the served pin only after authorized publication and verification of all assets.

## Sprint 4.6 machine connections

Keep browser consent in `internal/identity` and agent registration, claim and ingestion in `internal/agents`. Preserve manual and headless enrollment. A local proof confirms the machine only. Always require a signed-in user to approve the workspace. Grant only `agent:enroll`, keep progress visible only to its issuer in that workspace, and test both orderings of local startup and first telemetry. Never include approval secrets in URLs, logs, assistant prompts or fixtures copied from real sessions.

## Sprint 4.5 boundaries

Retain browser grant isolation and the read-only MCP default. Route all proposal decisions through the original issuer in Developers. Rehearse approval, replay, cancellation, expiry and revocation on disposable accounts. Never configure live provider bindings from a fixture. Test shell and Windows installers and verify provenance against the release workflow and master. Only dispatch a public CLI release with explicit authorization.

## Team updates

When asked what's happening with down bad, what needs attention or what to build next, start with a **live, read-only** check.

1. Read both [Sprint epics](https://github.com/orgs/shady-labs/projects/1/views/1) and [All issues](https://github.com/orgs/shady-labs/projects/1/views/2) on private GitHub Project 1. Use the GitHub connector or authenticated CLI. For a CLI read, run `gh project item-list 1 --owner shady-labs --limit 500 --format json` and compare the item count with `totalCount`. Fetch any remaining pages before claiming full coverage. Check In Progress, blockers and open P1 work, including standalone issues under Later.
2. Cross-check relevant issues, dependencies, comments and open PRs across downbad-interface, downbad-infra, downbad-agent and downbad-skills. Read the Parallel work section of open PRs for unmerged updates and work missing from the board. Verify merges on master and, where applicable, deployment or release evidence before calling work live.
3. Use the [dated handoff](HANDOFF.md#current-priorities-and-pending-decisions) and [roadmap](https://github.com/shady-labs/downbad-interface/blob/master/IDEAS.md) for context. Recheck [regional monitoring](https://github.com/shady-labs/downbad-infra/issues/125) while open. Priority alone does not schedule a sprint. Flag stale or conflicting records. If board access fails, say so, use accessible GitHub evidence and date any fallback. Never infer an empty backlog from a failed or partial read.
4. Brief the teammate on what shipped, what needs attention and the next decision. Group by outcome, link each relevant epic once and call out standalone decisions, blockers and failed or skipped checks. For roadmap questions, lead with the next relevant sprint and its goal. Keep detailed issue lists for explicit requests. Answer narrow questions directly. A status request authorizes no changes.

Keep acceptance evidence in issues and PRs. Brief summaries never reduce the verification required for delivery.

## Keep parallel work visible

The [documentation reminder](.github/workflows/docs.yml) warns on missing additions to the three root docs across the whole PR. Inspect the latest check summary. Review relevance and roadmap impact manually even when green.

- **Before starting**, check the live board, linked issue and open PRs across the four repos for overlapping work. Read the latest PR handoff and compare your branch with current master. Coordinate shared files and contracts. Preserve teammates’ edits when reconciling changes.
- **Before every push**, update this repo’s [handoff](HANDOFF.md), [README](README.md) and [Unreleased notes](CHANGELOG.md#unreleased) with the relevant changes. Date the handoff and record scope, checks, release state, pending decisions and next step. Refresh the top snapshot if priorities changed. Keep setup and component guidance accurate. Avoid duplicate entries or timestamp-only edits.
- **On every push**, keep one current “Parallel work” section in the PR description. Open a draft on the first authorized PR push if work is unfinished. Update that section in place, preserve other authors’ text and link the issue and companion PRs. Include scope, current evidence, blockers, next owner and any merge order. Mark pending checks honestly and update their outcome. Never copy secrets, customer targets or private board content into public updates.
- **Before merging**, reconcile new master and sibling changes. Keep the [shared roadmap](https://github.com/shady-labs/downbad-interface/blob/master/IDEAS.md) current when priorities, scope, decisions or delivery change. Coordinate one web edit per outcome and link it from sibling PRs. Distinguish proposed, merged and verified live work.
- **After merge**, verify deployment or release where applicable. Record evidence and remaining work on the PR or linked issue and reconcile the board. Keep an epic open until its full scope is verified. If a write is outside authorization or access fails, report the outstanding update. These instructions grant no additional permissions.

## Sprint delivery

[Sprint epics](https://github.com/orgs/shady-labs/projects/1/views/1) · [All issues](https://github.com/orgs/shady-labs/projects/1/views/2)

1. For a sprint request, filter both views by the Sprint field (for example `sprint:4.5`). Read every epic, its native sub-issues across repositories, acceptance criteria, blocking links and open PRs. Match milestones by title because numbers differ by repository. Flag missing cards or mismatched scope. Leave Later work unscheduled. A single issue request stays scoped to that issue.
2. Track outcomes, owners, release order and blockers in the delivery plan. Group compatible epics into one delivery plan. Work on independent tasks in parallel where authorized. Give each contributor a separate branch or worktree and avoid overlapping edits. Agree on shared contracts and fixtures first. Continue unblocked work when a prerequisite is pending.
3. Prefer one integrated PR per affected repository per sprint. Separate changes that require independent rollback, publication or review. Link the epic and each covered issue with fully qualified references. Include evidence against each criterion, skipped checks, launch order and rollback instructions. Use plain references for work that needs post-merge verification.
4. Run each repository's checks and a shared end-to-end scenario using disposable data. Refresh README, HANDOFF and Unreleased before pushing. A sprint request does not override release permissions, current checks, existing protections or publication rules. Ship compatible API changes before dependent clients. Verify each rollout before proceeding and stop dependent releases on regressions.
5. Move active cards to In Progress. After authorized delivery, record evidence on each completed issue, close it and verify Done on the board. Keep partial work open with an owner and next step. Close the epic only when all children and the integrated outcome are verified. Report PRs, deployed revisions and outstanding work across repositories.

Agree on the API contract and migration order with consumers. Test old clients against the new API and run database and worker tests with disposable fixtures. After an authorized rollout verify migration records, health and the worker heartbeat beyond 90 seconds. Correct committed schema changes with a forward migration.

## CI policy

Wait for the current PR checks before merging. Keep tests read-only on GitHub, pin actions by commit and use disposable data. Never pass production credentials to test jobs. Go verifies modules and runs vet, the race suite against disposable TLS PostgreSQL, a separate worker cycle, preview compilation and six CLI cross-builds. Run `bash scripts/test-postgres.sh` with Docker and OpenSSL 3 from the repo root to reproduce the database checks. The fixture binds to loopback, applies the 001–008 baseline, then exercises the migration ledger and runtime grants. Vercel alone runs live migration checks and deployment.

Read [CONTRIBUTING.md](CONTRIBUTING.md), [HANDOFF.md](HANDOFF.md), the [Go verification guide](docs/go-migration.md) and relevant feature docs before editing.

## Backend boundaries

- Keep scoped authorization in `internal/service/developer.go`, session-only key issuance in `internal/identity`, and digest storage, auditing and quota checks in PostgreSQL. Deny admin visits, bearer issuance, cross-tenant access and expired or revoked keys. Test these cases against the disposable TLS fixture.
- Keep MCP in `internal/mcp` on the scoped read callback. Never forward client-supplied paths, targets, credentials, raw errors or messages into tools. Test tool discovery and execution with distinct permissions. Update the OpenAPI operation list, CLI, web guides and [skills](https://github.com/shady-labs/downbad-skills) together when contracts change.
- Keep `cmd/downbad` on the REST boundary. Preserve validate, plan, dry-run and repeat-apply safety. Test all six OS/CPU builds before a CLI release. The infrastructure agent is separate.

- Use Go 1.27.5, standard library HTTP and pgx with TLS PostgreSQL on Supabase. Keep the API, worker, native agent, builds, migration runner, provisioning and verification tools in Go. Do not restore Node, npm, Express or SQLite here. React, TypeScript, Zustand, Express and esbuild belong in [the web repo](https://github.com/shady-labs/cockblock).
- Keep one API executable at `main.go`. Resolve workspace scope before calling `monitorapi.ServeScopedRead`. Keep SQL out of `internal/service` and reuse the radar predicate in `internal/postgres` for both publication and monitor visibility. Run `TestArchitecture` with the root suite.
- Wire routes in `internal/service`. Keep passkeys, sessions and admin checks in `internal/identity`, workspace operations in `internal/features`, monitor reads in `internal/monitorapi`, public endpoints in `internal/publicapi` and shared storage in `internal/postgres`. Enforce authorization and tenant isolation on the server. Keep public responses explicitly scoped, including the pilot radar allowlist.
- Keep enrollment and reporting in `internal/agents` and client sources and packaging in [downbad-agent](https://github.com/shady-labs/downbad-agent). Pin the exact signed Linux release asset and its matching SHA256SUMS and signature under internal/service/agentrelease. Verify all nine published assets, compare against a clean tagged module and update TestLinuxInstallerCompatibility without changing the trusted key. Do not import the agent module into the API or edit the generated script. Verify /install.sh against the previous release, test enrollment and reporting, and coordinate desktop URL and checksum changes with the web repo. Keep legacy downloads available. Use `internal/worker`, `internal/network` and `internal/outbox` for scheduling, probes and webhook delivery. Keep one production scheduler. Never run local polling against the pilot.
- Supply graphs through scoped Go reads and the web repo’s shared charts. Keep numeric server history in `internal/postgres/metrics.go`, range analytics in `analytics.go` and retention in the worker. Preserve empty intervals and sample weighting. Test tenant isolation, time boundaries, expiry and public field restrictions. Keep private telemetry and probe details off status pages.
- Append the next consecutively numbered SQL file in `supabase/migrations/`. Preserve applied files and the frozen baseline. Leave transaction control to `cmd/build`. Use backward-compatible changes and keep runtime and migration roles separate.
- Vercel builds this repo in `team-shady/cockblock-api`. Previews validate migration files only. The guarded production build applies pending migrations and checks runtime privileges before promotion. Verify the applied list and preflight logs. A deployment rollback cannot undo committed SQL. Fix schema issues with a forward migration.

## Local checks

Format changed Go files with gofmt. From the repository root run the following checks.

```sh
go vet ./...
go test -race -count=1 -p 1 ./...
VERCEL_ENV=preview VERCEL_OUTPUT_FILE="$(mktemp -d)/server" go run -buildvcs=false ./cmd/build
```

For database changes and affected integration paths use disposable loopback TLS PostgreSQL fixtures per the [verification guide](docs/go-migration.md#verification). SQL tests skip without fixture settings. Run the worker-only suite separately on an empty test database. For agent changes verify builds on all supported targets. After deployment check API and worker health beyond the 90-second heartbeat window.

## Shared workflow

1. Start a short-lived branch from the latest `origin/master`. Preserve local edits. Use a fork if needed. Open a PR into protected `master` for each affected repo. Never push directly to `master`.
2. Keep the existing stack and component boundaries. Use **down bad** in product copy and docs. Preserve deployed URLs, passkey origins, cookies, configuration keys, agent identifiers and webhook headers. For a shared contract change, link the PRs, keep the old client working and deploy the compatible API first.
3. Add regression coverage for behavior changes. Run the local checks below. Report what ran, what skipped and any failures. Vercel previews do not run the full suite. Keep live credentials and customer data out of tests, previews, commits and logs.
4. Follow [Keep parallel work visible](#keep-parallel-work-visible) on each push.
5. Include test evidence and release considerations in the PR. Check the Vercel preview for the current head commit. Merge only when authorized and checks pass. Confirm GitHub removed the merged source branch. Leave unrelated branches alone.
6. Merging into `master` triggers production on Vercel, including docs-only merges. After release, verify the deployed SHA, affected pilot routes and [health](https://overline-pilot.vercel.app/health). Follow [RELEASING.md](RELEASING.md) for deployment and rollback. A ready preview alone does not confirm production.
