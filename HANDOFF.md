# down bad API handoff

## Radar synthetic baseline · 26 Dec 2026

Test-only baseline and local experiment evidence, prepared for a draft PR after focused QA/Optimisation review. Backend owns the baseline, related documentation and subsequent PR checks/review fixes. No deployment, schema or runtime change is part of this work. The API handler and existing tests were restored byte-for-byte after rejecting a serialized-cache candidate. Keep #69 and #73 open and their native dependency unchanged; this does not cover the other API routes, SQL/pool profiling, worker lag, instrumentation overhead or sustainable throughput in #69.

Environment: source `ac3781ee8c0fdf5685994a6f481d6d75b69c3577`, Apple M2, darwin/arm64, macOS 27.2.1 (26B131), Go 1.27.5, GOMAXPROCS=2. The exact official `go1.27.5.darwin-arm64.tar.gz` archive was verified against SHA256 `fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0` before user-local installation. No global PATH/profile or manifest changes. Power/background workload was not controlled, so variability and outliers remain relevant.

The deterministic full fixture has ten synthetic monitors, 24 live samples each, no incidents and full 24/28/30/90 bucket windows. Fixed serverTime is 1800000000000. Response length including newline is 143,129 bytes; SHA256 of the response **without** newline is `4069a3559bf5787aed3bcaeab8150f03e0f70d071f34482df964f9a4f7febaf0`. Empty response length is 40 bytes including newline, hash without newline `521f245df51e6162d039109fda9626a88f281605bc15f8eb8272083b03db871d`. This independently generated workload is not the historical 148,489-byte #68 fixture and does not satisfy exact reproduction of that fixture. Nil, empty, escaped Unicode/HTML, partial/null and malformed RawMessage responses are checked against the runtime handler by `TestRadarSyntheticBaselineParity`.

Reproduction from the repository root, using an explicitly selected Go 1.27.5 bin directory on PATH and GOTOOLCHAIN=local:

```sh
GOMAXPROCS=2 RADAR_HTTP_SAMPLE=1 go test -mod=readonly ./internal/service -run '^TestRadarHTTPBaseline$' -count=1 -v
GOMAXPROCS=2 go test -mod=readonly ./internal/service -run '^$' -bench '^BenchmarkRadar(Encoder|Mixed)$' -benchmem -benchtime=1s -count=3
```

These commands reproduce only the retained baseline. The rejected candidate, paired comparison and heap sampler are not included in this repository and cannot be reproduced from this checkout; their results below document the local experiment only.

Fixture construction is outside timing. The encoder reuses a bytes.Buffer and envelope; its allocations do not represent a whole HTTP response. HTTP is serial loopback TCP with reused client connections and complete body draining, 100 warmup requests followed by 3,000 measured requests per case/run and three runs. The test-only frozen reference injects only the clock into the original handler, with a parity check against the actual handler; it must be reviewed after runtime edits. Advancing that clock by 8,001 ms forces one refresh per request on the same warm handler. The injected read returns synthetic items immediately: no SQL, pool, network probe, cold start or database timing is included.

Final experimental HTTP samples were paired baseline/candidate, reversing order in run 2. All numbers below are p95 milliseconds, each computed from 3,000 individual request durations; these are the three individual run samples, not p99 estimates or confidence intervals.

| Path | Baseline runs 1 / 2 / 3 | Rejected candidate runs 1 / 2 / 3 |
| --- | --- | --- |
| Full warm | 0.471583 / 0.378834 / 0.449500 | 0.127750 / 0.117666 / 0.119292 |
| Empty warm | 0.063500 / 0.072458 / 0.066542 | 0.062584 / 0.061833 / 0.070542 |
| Full refresh | 0.408083 / 0.436041 / 0.430500 | 0.540125 / 0.522959 / 0.526083 |

Warm savings exceed the >=10% and >=0.10 ms experiment gates in every pair. Refresh deltas are +0.132042 / +0.086918 / +0.095583 ms: the first run exceeds the max(5%, 0.10 ms) guardrail. The median delta narrowly fits, but that is insufficient confidence to retain a candidate with this guardrail. Empty warm fits the guardrail. Runtime optimization was discarded rather than selecting favorable samples.

Encoder samples (ns/op, 1 second per sample, three repeats): full baseline 201878 / 201850 / 200125; cached assembly 2367 / 2783 / 2341. Empty baseline 610.1 / 578.0 / 719.3; cached assembly 24.83 / 26.49 / 25.03. Baseline encoder is 136 B/op and 9 allocs/op, versus 0 and 0 with pre-encoded items and a reused output buffer. Precomputation is deliberately excluded here and included in refresh measurements. This passes only the encoder gate (>=25% lower B/op, no allocation-count increase), not the complete acceptance criteria.

Handler elapsed CPU-work proxy (discard writer, ns/op; this is not a process CPU profile): full refresh baseline 200832 / 204196 / 201266, candidate 220251 / 217242 / 218420. At the hypothetical 99:1 hit/refresh mix, baseline 208059 / 204812 / 203427, candidate 5362 / 5426 / 5339. Baseline is 584 B/op and 18 allocs/op for both; candidate refresh is 147598–148105 B/op and 8 allocs/op, mixed is 1650–1667 B/op and 5 allocs/op. Mixed work improves, but allocation volume increases despite fewer objects. The synthetic ratio is a sensitivity case, not observed customer traffic; ns/op does not prove the process CPU gate.

A separate 100-refresh heap sample kept handlers live across GC. Baseline heap before/warm/after-GC: 826816 / 1045400 / 1044384 bytes, sampled peak 1105152. Candidate: 873496 / 1340200 / 1339184, sampled peak 4144776. These are process heap observations, not RSS or exact per-instance memory. Candidate source bounded idle response buffering to one buffer plus current encoded items and in-flight responses; serial GC observations did not grow across generations. Concurrency/peak-memory acceptance is incomplete and cannot be inferred from this sample.

The discarded prototype preserved the original encoder-error fallback instead of introducing a 503. Before the final buffer implementation, focused candidate tests passed fixed-time body/header/newline/null/escaping parity, malformed RawMessage committed-status behavior, writer failure, strict expiry equality, completion-based expiry, cancellation, one concurrent refresh, error caching, removal and independent handler instances. Its later in-flight test and final candidate race checks were not executed before rejection; do not treat them as passed. Current runtime still serializes reads under its mutex, caches success for eight seconds and read errors for three seconds after completion, and allows old in-flight snapshots to finish. Invalid encoding still uses the existing writer's ignored error semantics. Publication SQL and predicates were never changed.

An initial encoder and HTTP trial accidentally overlapped; those timing results were excluded. Serial actual-handler baselines were then run, followed by the controlled-clock matched comparisons above. An earlier fresh-handler-per-request refresh surrogate incurred cold setup costs and was superseded for warm-refresh decisions. These discarded trials are not production or acceptance evidence. No production requests or database fixtures were used.

Final checks passed: `go vet -mod=readonly ./...`; `GOMAXPROCS=2 go test -mod=readonly -race -count=1 -p 1 ./...` (including root architecture checks, with disposable DB settings explicitly empty); focused runtime cache/privacy and synthetic-reference parity tests; and the preview build with a temporary output directory, using `VERCEL_ENV=preview` and `go run -mod=readonly -buildvcs=false ./cmd/build` (`Migration checks complete: validation only`). The HTTP sampler is opt-in and skipped in ordinary suites. A focused verbose run confirmed `TestRadarVisibility` skips without the disposable TLS database; database-backed integration and the separate empty-database worker cycle were not exercised. `git diff --check` passed, and runtime handler/existing tests compare identical to the initial revision. There is no public release, and no runtime behavior to roll back. Remove the baseline benchmark file and this documentation to discard the remaining local work. Any future cache attempt should first address refresh allocation/latency, agree how to assess variance, then rerun equivalent HTTP/compatibility/freshness/failure/race checks with the full gates; encoder savings alone do not justify shipping.

## Current priorities and pending decisions

**Documentation reminder · 26 Dec 2026.** The [PR workflow](.github/workflows/docs.yml) reads changed filenames and addition counts without checking out code. Opening, reopening and new commits trigger it. Editing the handoff in the PR description does not rerun it. Check the latest summary after pushing. An incomplete file list calls for manual review. Verify meaningful edits, per-push freshness and any shared roadmap change during review. See the workflow PR for fixture tests and rollout evidence. No branch rules change.

**Parallel work · 26 Dec 2026.** Read the [open PRs](https://github.com/shady-labs/downbad-infra/pulls) alongside the board for changes since this snapshot. Keep the [PR handoff](.github/pull_request_template.md) current on every push. This docs-only change follows the [coordination rules](AGENTS.md#keep-parallel-work-visible). Check its PR for test and merge evidence. The location release is in review.

**Snapshot · 26 Dec 2026.** Follow [Team updates](AGENTS.md#team-updates) and refresh the [live board](https://github.com/orgs/shady-labs/projects/1/views/2) before briefing a teammate. Issue #125 is in progress. Older rollout notes below describe their own release dates.

- **Shipped** — Sprint 4.9 linked server and endpoint setup with [agent v1.5.0](https://github.com/shady-labs/downbad-agent/releases/tag/v1.5.0). Sprint 4.10 added verified email alerts, audited admin controls and branded messages ([web](https://github.com/shady-labs/downbad-interface/pull/91), [API](https://github.com/shady-labs/downbad-infra/pull/124), [setup guidance](https://github.com/shady-labs/downbad-skills/pull/30)). Provider acceptance was confirmed. Gmail rendering still needs recipient feedback.
- **In review · 26 Dec 2026** — [HTTP locations](https://github.com/shady-labs/downbad-infra/issues/125) adds one location per public HTTP monitor. Go vet, signed TLS tests, the disposable PostgreSQL race suite, worker-only gap and outage checks, previous API rehearsal, preview build and both regional packages passed locally. Review the [deployment guide](docs/http-locations.md) before setting any regional binding. QA owns independent checks in all three locations, gaps versus target failures, preview and CI review. Deploy the compatible API first, verify migration 020 and advancing worker health, then release web. No production rollout yet.
- **Next numbered milestone** — Sprint 5 covers [asset inventory and findings](https://github.com/shady-labs/downbad-infra/issues/80) and the [security dashboard](https://github.com/shady-labs/downbad-interface/issues/54). The [roadmap](https://github.com/shady-labs/downbad-interface/blob/master/IDEAS.md#proposed-roadmap) keeps performance work conditional on measurements.
- **In this repo** — Keep one scheduler. Define regional timing and missing-coverage semantics before enabling any new alert behavior. [Maintenance PR #17](https://github.com/shady-labs/downbad-infra/pull/17) showed conflicts and a failing check. Check whether newer dependency updates supersede it before proposing a refresh.

**Briefing verification** — Go vet, the disposable TLS PostgreSQL race suite, separate worker cycle and preview build passed locally. Check the docs PR for hosted results. Verify the Vercel production SHA after merge.

## Branded email previews

The sender uses one embedded HTML template for verification, test, outage, server issue and both recovery messages. The plain version ends with the same action link. Both the queue and copy use the original creation time and 30-minute lifetime. Keep .dockerignore in sync with the embedded template.

For an offline preview, create an empty directory, set BRAND_PREVIEW_DIR to its absolute path and run `go test -count=1 -run TestEmailLayouts ./internal/emaildelivery`. The fixture emits synthetic messages and removes the usable verification URL. Never preview using customer data. The web project must already serve both v1 PNG paths before enabling this template. No migration, credentials or client update required. Revert the API template first and retain the published artwork. The disposable TLS database, worker, preview build and all six template fixtures passed locally. After the production rollout, check the delivery state and ask recipients to review Gmail rendering separately. Provider acceptance alone cannot establish inbox placement.

## God Mode and alert creation

The web client sends X-Downbad-Workspace for the visited workspace on email management requests. Require a matching, unexpired visit and browser session. Keep the recipient proof endpoint outside the visit. The existing access log records the admin, workspace and method with a fixed class for recipients, rules or tests. An allowed request can still fail validation. Check delivery history separately.

Roll out this compatible API before the alert picker. Migration 019 is already live. No new SQL, sender configuration or binary releases. Local TLS integration tests cover workspace separation, verification, test queueing, audit entries and suppression after disable. Recheck production preflight and worker progress after merge without sending live mail. To roll back, restore web first and API second.

## Sprint 4.10 · Verified email alerts

[Operating guide](docs/email-alerts.md) · [Existing multi-channel backlog](https://github.com/shady-labs/downbad-infra/issues/42). This increment covers private email rules only. Keep public subscriptions and other channels separate. The release does not change agent or CLI versions.

Deploy migration 019 with the guarded API build. Check the applied list, runtime permissions, signed installer bytes and worker progress after 90 seconds. Deploy web then skills. Keep the existing webhooks. Verify sender activation separately using an approved inbox. Tests exercise a fake provider, never actual customer delivery. Without production-only BREVO_API_KEY and BREVO_SENDER_EMAIL, email stays disabled. Removing the settings and redeploying stops the sender. Roll back the web before API binaries, retain 019.

Vercel metadata confirmed both settings on Production only. The sender is verified in Brevo with a free mailbox domain warning. Before depending on it for incidents, test confirmation, a rule notification and recovery in an approved inbox. Authenticate the eventual sending domain. Fake delivery, CLI checks and the previous-executable rehearsal passed against disposable fixtures.

The independent review covered recipient boundaries, check history, missing telemetry, cancellation and recovery after cooldown. Keep the regression tests and disposable TLS database rehearsal with the previous API. Alert evaluation uses server reports and confirmed monitor states. Provider acknowledgement can precede a bounce. Do not claim inbox delivery from it.

## Agent v1.5.0

[Release](https://github.com/shady-labs/downbad-agent/releases/tag/v1.5.0) from a804831212a3b8fa9fc237d9862c654484b64b58. Verified the signature, all nine asset digests and a clean module rebuild of the six executables and installer. The install.sh SHA-256 is `391d2cc0d7113e2beeb76f830a21faf96d9a8090d3b32f0eb5b773c89c820bd4`. Keep the signed manifest, detached signature and embedded installer together.

Migration 018 already supports the optional public endpoint. No new SQL or CLI release. Deploy the API first. Confirm the installer bytes on all three routes and check that the healthy worker advances before rolling out web pins and the setup skill. Managed agents follow local policy. To halt distribution revert web and API pins together. Use a higher signed release for machines already updated.

## Sprint 4.9 · One browser approval

Ship API migration 018 before the interface, agent and skills instructions. It adds optional fields to expiring device requests. The old API still handles ordinary enrollment on the new schema. A proposal without a recorded browser decision authorizes no monitor. Restore the previous clients first if necessary, leave 018 intact, and correct SQL using a forward migration.

`internal/identity` binds the optional public target to the machine request. `internal/agents` handles the first report. `internal/features/coverage.go` coordinates it with the desktop running signal and the existing-server dashboard path. Both use the same private-match, quota and link checks. The agent never receives workspace write credentials. Monitor creation is due immediately. A missing result is pending until the worker reports. See [recovery instructions](docs/reliability.md#connect--monitor).

Local verification covers Go vet, module integrity, preview compilation, six CLI builds, installer fixtures, disposable PostgreSQL 17 with TLS, race tests and worker execution plus API 5b4d8a7 before and after migration. The combined fixture covers headless and desktop startup, legacy enrollment, repeated requests, suspended access, stale target, denial, expiration and quota conflicts. Installer pins are unchanged in this PR. Require green hosted checks and a matching preview before merge. After deployment confirm migration 018, preflight, signed-out access denial, API and worker health and fresh observations past 90 seconds.

## Sprint 4.8 · Connect monitors and servers

The API adds [explicit dashboard links](docs/reliability.md#monitor-and-server-links). Migration 017 starts empty, with workspace-qualified foreign keys and no backfill. Agent enrollment still creates only a server. A monitor alone cannot confirm installation. Check the approved workspace and the exact request’s server ID for a stored report before offering a link.

Local checks use Go 1.27.5, six CLI builds, the preview build, TLS PostgreSQL 17 race tests and the separate worker suite. The previous API at `53b1077` was exercised before and after migration. Dashboard tests cover wrong workspaces, admin visits, duplicate requests, deletion, target changes and restricted access. Enrollment fixtures cover Windows, macOS and Linux.

Linking compares the displayed target under a row lock. A stale selection returns 409 without exposing the previous or current target. Test coverage includes stale and empty targets and a replay of the pilot grant block after migration 017. Runtime checks require select, insert and delete privileges on the link table and reject update privileges.

Pending rollout at authoring. Deploy the API first and verify migration 017, runtime grants and health beyond 90 seconds. Then deploy the dashboard and verify both directions in a disposable workspace. Roll the dashboard back first if needed and leave 017 in place. Before restoring the new API, review links if targets changed under the old API. Use forward migrations for schema fixes. No agent update is required. CLI preview copy changes take effect on the next CLI release.

## Agent lifecycle API

[Lifecycle contract](docs/reliability.md#agent-lifecycle) covers the two host calls, dashboard settings and accepted version header. Migration 016 adds per-machine policy, last build and helper status on the existing server row. Existing agents stay unmanaged until someone schedules a helper locally. Keep the original server identity and bearer. A helper status or check request alone cannot establish a healthy upgrade.

Local verification passed with Go 1.27.5, vet, the preview build, CLI packaging and shell checks, and the TLS PostgreSQL 17 race suite. Rehearsed the previous API at `0808545` before and after migration, including the worker. The integration tests cover dashboard isolation, policy retention, legacy reports, rejected metadata and revocation.

## Verified agent v1.4.0 distribution

Migration 016 went live with API 995fa81. Runtime preflight and worker checks passed. The gateway at 63d640a forwards build metadata only on reports. Disposable Chrome, TLS PostgreSQL and real API checks kept two readings on a single server across the simulated client change. Reviewed policy permissions and token boundaries independently.

The agent [v1.4.0 release](https://github.com/shady-labs/downbad-agent/releases/tag/v1.4.0) passed the hosted lifecycle checks. Verified the release commit, all nine files, Ed25519 signature, clean module and generated script before adoption. Compare the public /install.sh on the pilot and API to SHA-256 85919f10b7c46831c258858cb06233f65d8244f6d52299efc478c17254598e52. CLI remains v1.1.2. Use an existing server’s Agent updates command for an in-place transition. Never re-enroll a working machine.

Verify preview and production SHAs, installer bytes, worker progress over 90 seconds and both web guides. Restore the previous v1.3.2 distribution and matching web pins if necessary. Keep the backward-compatible API and migration. Managed hosts can pause automatic application and wait for a higher signed fix. Never change tags.

## Passkey maintenance and CLI v1.1.2

Go 1.27.5 enables go-webauthn v0.18.2 to handle the existing ML-DSA-44 public keys directly. The single assertion path uses the configured browser origin and strict signature policy. Existing counters, session binding, single-use challenges, user verification and presence remain required. No credential rewrite or database migration is needed. Dependabot now includes all three previously deferred minor updates.

The synthetic ML-DSA-44 assertion suite passed with both verifiers. The TLS PostgreSQL suite passed for ES256 registration, sign-in, backup enrollment and replay. Independent review and a disposable Chrome rehearsal passed for both an existing backup key across the API upgrade and fresh registration. Preserve the requested credProps extension in primary registration verification. Hosted checks passed and Dependabot completed a clean run with all three exceptions removed. Restore the previous API deployment on a sign-in regression.

## Go 1.27.5 maintenance

The API, worker, CLI and Docker build use Go 1.27.5. CI and Vercel read go.mod. The URL parser moved to github.com/nationallibraryofnorway/whatwg-url v0.9.2 and x/term to v0.49.0. Both resume monthly updates. Preserve target identity, including internationalized hosts and encoded paths. The separate passkey change above completes the dependency updates.

Local Go module verification, vet, the TLS PostgreSQL race and worker suite, preview build, six CLI builds and shell installer checks passed. Docker uses a pinned multi-platform builder. Include the embedded installer files in its build context. Verify the production SHA, unchanged migration ledger and advancing readings beyond 90 seconds. Roll back the deployment if required. No new migrations or changes to existing downloads in this step.

## Sprint 4.7 · Verified installer promotion

[Data integrity](https://github.com/shady-labs/downbad-infra/issues/98) promotes [CLI v1.1.1](https://github.com/shady-labs/downbad-infra/releases/tag/cli-v1.1.1) after the signed manifest, master commit and six binaries were checked. The release candidate stays unchanged. Verify GET and HEAD for both hosted CLI installers after deployment. To undo the CLI promotion alone, restore SERVED_VERSION to v1.1.0. Existing CLI installations do not auto-update.

### Linux distribution

[Monitoring reliability](https://github.com/shady-labs/downbad-infra/issues/99) and [Agent reliability](https://github.com/shady-labs/downbad-agent/issues/28) use the signed [v1.3.1](https://github.com/shady-labs/downbad-agent/releases/tag/v1.3.1) installer asset for new Docker setups. Its SHA-256 is `94cdcda086ec83164faae9fe6726564797f75f02d39b7990ab6562db7a15083b`. The API no longer imports v1.1.1 or needs the agent’s Go 1.26 toolchain. Client development stays upstream. Do not edit generated release bytes.

Verified the nine assets, detached manifest signature, live tag, clean module archive and local installer match. Go 1.25.12 passed vet, race tests with disposable TLS PostgreSQL 17, worker checks, preview compile, six CLI builds, shell fixtures, manifest verification and local installer byte checks. Hosted CI covers Windows. After deployment compare GET /install.sh byte-for-byte and check worker health across the heartbeat window. Revert the pin PR to restore the original installer without deleting any installed host, credentials, historical releases or data.

## Sprint 4.7 · Product quality and reliability

The API owner ships first. Current local evidence covers the four [delivery epics](https://github.com/orgs/shady-labs/projects/1/views/9) with [contracts and operator guidance](docs/reliability.md).

- [Data integrity](https://github.com/shady-labs/downbad-infra/issues/98) — PATCH rejects unconfirmed changes and open automatic incidents. CLI dry runs, refusal, explicit replacement and repeat apply passed against the local PostgreSQL fixture. Verify the dashboard and keep prior CLI binaries on safe errors until a separate release.
- [Monitoring reliability](https://github.com/shady-labs/downbad-infra/issues/99) — Refresh cannot renew stale samples. Queued automatic retries respect disable and resource ordering. Worker progress, partial collection and scoped MCP fields have fixture coverage. Verify public pages, admin progress and webhook behavior after rollout.
- [Agent reliability](https://github.com/shady-labs/downbad-agent/issues/28) — An expired, provably unclaimed ticket can be cleared once. Lost-response, wrong-workspace, racing recovery and old reporter tests passed. Verify native flows separately. Keep legacy downloads until an authorized installer pin update.
- [Customer experience](https://github.com/shady-labs/downbad-interface/issues/72) — Adding a passkey requires fresh proof in the original session. Two simulated authenticators, cancellation, cross-account, expiry and replay cases passed. The integration lead reviewed the passkey change independently. Verify both browser credentials with the new interface before closing.

Local checks passed on Go 1.25, including vet, module verification, the race suite with disposable TLS PostgreSQL 17, separate worker execution, previous API rollback rehearsal, preview validation, six CLI builds and the shell installer fixture. Windows installer execution remains with hosted CI. No public CLI or agent release is part of this API change.

Before promoting the clients, confirm Vercel applied `015_reliability.sql` once, completed the restricted-role checks and serves the merged SHA. Verify public health and advancing worker activity beyond 90 seconds. If needed, revert dependent clients first. Keep SQL in place and use a forward migration. The previous API executable lacks the replacement guard, so suspend target changes during rollback. Check deployed revisions and client evidence in the sprint PRs.


### Historical release staging · CLI v1.1.1

The release candidate is v1.1.1 for reviewed monitor replacements. Both hosted installers and HEAD checks remain on v1.1.0 through publication. The release owner must wait for green master CI and dispatch Publish signed CLI on that exact master revision. Freeze other API merges until the workflow verifies and publishes all eight assets. Verify the downloaded attestation against the workflow, source SHA and master ref. Check all six hashes, then promote only SERVED_VERSION in the installer PR. If publication fails, keep the previous pin and inspect the draft. Existing users keep their installed CLI.

Local release checks cover the served pin for GET and HEAD, missing artifact handling, the shell installer, CLI build matrix and server preview. Windows checks and the full TLS database suite run in CI. Production promotion and release evidence belong in the release record.

## Sprint 4.6 · Browser-first machine enrollment

The API accepts a desktop challenge and port, verifies the user-approved proof or fallback code and tracks installation for the approving user and workspace. The agent submits its service check and the API checks for server history independently. Machine enrollment grants only `agent:enroll`. MCP, CLI and browser automation remain separate. See the [contract](README.md#machine-authorization-contract).

Deploy the API first. Confirm `014_connect_desktop.sql` and runtime preflight in build logs, verify the deployed SHA and check worker health again after 90 seconds. Then release the compatible interface and native agent together. The API keeps its existing embedded Docker installer pin. Verify any installer update against the separate signed agent release. If a release fails, revert the interface and agent guidance first. Leave additive SQL in place when rolling back the API. Pending desktop requests may need to restart using a code.

Local verification passed Go module verification, vet, the race suite, a preview build, six CLI builds and installer tests, plus disposable TLS PostgreSQL 17 migration, worker and previous-executable rollback tests. The integration tests cover approval and replay, workspace isolation, duplicate registration, failure, expiry, old code clients and both orders of first report and local startup. Use `PREVIOUS_API_REF=origin/master bash scripts/test-postgres.sh` before merge for a disposable TLS migration and rollback rehearsal. Verify the actual desktop browser, OS prompts and running service separately on each clean OS. Production and native results belong in the release record.

## Assistant approvals

MCP initialization and propose_change describe the consent boundary. TestSession checks the negotiation contract. No new scopes, mutations or migrations. Reconnect clients to refresh instructions. Revert the instruction change to roll back. Verify native choices and chat fallback separately in the target client. Automated tests check the instructions, not the rendering in third-party clients.

## Machine enrollment

Deploy the API first. Migration 013 extends device_requests without granting machine access to developer_keys. Confirm the migration and runtime preflight on production before shipping the interface, then check worker health after 90 seconds. The client must never treat ticket exchange as proof of reporting. Check the exact server, workspace and membership, and keep registration serialized against manual additions. No binary release. Roll back the UI first, then the API if needed. Leave applied SQL in place.

Verified locally with Go vet, race tests, disposable TLS PostgreSQL, previous API rollback, separate worker tests, preview build, six CLI builds and a virtual passkey through the interface. Three platform fixtures claimed a single ticket each and posted synthetic reports. Actual host installation is a separate OS test.

## Sprint 4.5 · rollout

Apply migration 012 with the guarded API deployment. Verify the ledger, runtime preflight, health and a second worker heartbeat after 90 seconds. Keep agent v1.1.1 pinned. Release the CLI via [keyless publication](docs/cli.md#verified-installation-and-recovery) after master CI. Ship the compatible Developers UI before setting DOWNBAD_MCP_APPROVALS=1 and redeploying. Default grants stay read-only. Disable the flag and redeploy on regression. Roll back the executable separately from schema fixes. Use a forward migration only.

Disposable TLS PostgreSQL, previous API compatibility, worker, six CLI builds, signed webhook fixtures and virtual-passkey browser rehearsal passed locally. Independent review cleared scoped proposals after the gateway fix. Check Windows installer CI and the public attestation before announcing downloads. No live provider bindings are included. Follow [operator setup](docs/provider-events.md). Confirm release evidence on the linked PRs.

## Sprint 4.4 access review

Roll out migration 011 and this API before the browser session changes. Follow the [rehearsal and recovery checklist](docs/release-safeguards.md). The access tests exercise two isolated owners, workspace switching, scoped key rotation, CLI and MCP denial, role separation and concurrent agent claims. See [audit decisions](docs/audit.md) for retention and offboarding.

The [telemetry contract](docs/optional-telemetry.md) is for future opt-in sources. No collectors were enabled. Keep MCP read-only until separate approval tests pass. Check the current deployment logs and retain revision-specific decisions privately.

## Production source correction

The documentation build for #90 stopped before promotion. Both GitHub URLs resolve to repository ID 1510385126. The guard now requires the current slug `downbad-infra` and rejects the old name. The new fixture reproduced the rejection before the fix. Run TestBuildContext, the race suite and preview validation, then check the production migration count, runtime preflight and worker heartbeat. No migration files, deployment credentials or project names changed.

## Sprint handoff

Follow [team updates](AGENTS.md#team-updates). Lead with the goal and one line per epic across repos. Flag decisions and blockers up front. Keep detailed verification and rollout evidence below the summary or in linked PRs.

Go vet, race suite and preview build passed locally. Database integration and the worker fixture run in CI. No SQL or runtime code changed. Check the current PR and master runs for final results.

[Sprint epics](https://github.com/orgs/shady-labs/projects/1/views/1) · [All issues](https://github.com/orgs/shady-labs/projects/1/views/2) · [Delivery procedure](AGENTS.md#sprint-delivery)

The roadmap groups existing issues under cross-repository epics. The two performance epics belong to Sprint 5.5. Start with [Sprint 4.4](https://github.com/orgs/shady-labs/projects/1/views/3) for hardening and [Sprint 4.5](https://github.com/orgs/shady-labs/projects/1/views/4) for onboarding. The independent release decision in shady-labs/downbad-infra#25 gates browser authorization. Check live blockers before starting.

At each handoff record the sprint, epics, active PRs and owners, verified revisions, checks run or skipped, remaining dependencies and the next safe release step. This change only documents coordination. No sprint features or releases are included.

Agree on the API contract and migration order with consumers. Test old clients against the new API and run database and worker tests with disposable fixtures. After an authorized rollout verify migration records, health and the worker heartbeat beyond 90 seconds. Correct committed schema changes with a forward migration.

## GitHub Actions

[GitHub Actions](.github/workflows/ci.yml) runs on pull requests to master, pushes to master and manual runs. Local vet, race and worker suites passed with fresh TLS PostgreSQL. Preview validation and six CLI checksum checks passed. Check Vercel preview and production migration logs. No SQL changes. Check the current PR and master runs on GitHub. Branch protection remains unchanged.

## Infrastructure agent split

[Agent PR #2](https://github.com/shady-labs/downbad-agent/pull/2) is merged and [v1.1.1](https://github.com/shady-labs/downbad-agent/releases/tag/v1.1.1) is published. See the [history map](https://github.com/shady-labs/downbad-agent/blob/master/HISTORY.md). Change client code and installer packaging there. This API pins the module in go.mod and go.sum, embeds the installer at compile time and owns enrollment, reporting, retention and revocation. Update the compatibility digest only after reviewing the complete rendered script.

Local checks passed for module verification, vet, race tests with disposable TLS PostgreSQL, the separate worker suite, Docker and the database-free preview. The served script matched the previous pilot byte for byte. All four active desktop hashes matched the original downloads. Keep those releases available. The agent was built for all six targets. Windows tests were cross-compiled only.

At PR creation, verify Vercel preview before merge. Check production SHA, migration log, runtime preflight, installer bytes on the API, web and pilot domains, signed-out routes and health beyond 90 seconds. No new SQL, credentials, scheduler or host changes. Restore the previous API deployment on regression. Leave desktop commands pinned until a separately tested client upgrade.

## Sprint 4 · Developer platform (historical rollout)

Deploy this PR first. The Vercel production build applies 010_developer_access.sql and checks runtime grants. Keep the existing scheduler, passkey origin and agent installer. Verify the production SHA, migration name, runtime preflight, installer, status and health beyond 90 seconds before completing rollout. Revert the deployment for a runtime regression. Keep applied SQL and use forward migrations.

Go vet, race tests, disposable TLS PostgreSQL ledger, tenant and permission tests, separate worker tests, installer syntax and Vercel preview build passed locally. The official MCP SDK exercised all 14 tools, restricted discovery, redaction and revocation. The CLI applied four local changes, then planned zero. Six CLI binaries cross-built. Release and hosted checks pending at PR creation. Publish cli-v1.0.0 with checksums and coordinate the web and skills repos.

CLI login requires manual entry of the browser-issued key at the hidden prompt. No automatic OAuth grant. Keep hosted MCP read-only. Deployment events are explicitly recorded. Private checks stay with the infrastructure agent. See [CLI reference](docs/cli.md).

## Sprint 3.5 · Observability

Release this API before the web change. The guarded production build applies 009_server_metrics.sql. Verify the applied list, runtime privileges, status history and worker health beyond 90 seconds. Production promotion is pending at PR creation. Rollback restores the previous binary and leaves the additive table intact. Keep the release ledger. Existing agents need no reinstall. Numeric history starts with new reports. The live inventory cache is unchanged.

Go vet and race suites for both modules, isolated TLS PostgreSQL migration, rollback, idempotence, percentiles, privacy, retention, scheduled worker, installer syntax, preview build and runtime preflight passed. A synthetic agent report returned 204 and the authenticated dashboard exercised historical reads. Keep the public feed free of server data and private response details.

## Radar timeframe history

The allowlisted radar query now groups the existing 90-day check history into sparse rolling buckets. Window totals and chart values come from the same checks. Keep the raw samples for Live. No migration, cron or credential change.

Passed Go vet and race tests in both modules, TLS PostgreSQL fixtures including exact cutoffs, mixed states, averages, missing latency and missing intervals, separate worker run, installer syntax, preview build and runtime preflight. Production verification pending at PR creation. Deploy before web and verify bucket totals, public health and worker heartbeat. Restore the previous Vercel build for rollback.

## Live gateway and radar timing

HTTP and TCP probe scheduling advances from the prior due time. A late completion skips missed slots without replaying probes. Heartbeats retain the original deadline logic. Radar adds serverTime and nextDue in Unix milliseconds with an eight-second per-instance cache. Keep the original allowlist and one scheduler.

Go vet and race suites in both modules, disposable TLS PostgreSQL, the isolated scheduled worker test, installer syntax, preview build and runtime preflight passed. Release before the web PR. Production verification pending at PR creation. Check build logs, worker health beyond 90 seconds, and successive public timestamps. No SQL, secret or cron changes. The prior deployment accepts the same data for rollback.

## Architecture cleanup

The root executable owns startup. Session checks run through identity and workspace keys resolve through the store. Monitor reads consume the authorized scope. The radar feed and authenticated visibility labels share a PostgreSQL predicate. Keep the existing published flag for older clients.

Verified vet and race tests in both Go modules, disposable TLS PostgreSQL integration tests, the separate scheduled cycle, installer syntax, Linux amd64 and macOS and Windows amd64/arm64 builds, preview build and runtime check. Cross-builds do not verify native installation.

Release this API before the companion web change. No schema or credential changes. At PR creation production verification is pending. Check the deployed commit, migration preflight, radar feed and worker heartbeat after promotion. Roll back the API deployment if needed.

## Agent workflow

[AGENTS.md](AGENTS.md) now documents Go package ownership, native agents, fixture safety and the production migration gate. Keep the shared workflow aligned with the companion repo. Go vet and race suites passed in both modules, along with installer syntax and the preview build. Optional PostgreSQL fixtures were not configured. This documentation change follows the normal PR and Vercel release path. No application, schema or credential changes.

## Public radar

The pilot now runs ten HTTPS monitors, including eight new two-minute checks. The direct GitHub API rejects the anonymous probe, so use GitHub Status API. The new third-party checks stay off the service status page. Radar publication is independent of the published flag. Pause, rename or remove an entry to stop radar sharing, or disable the pilot page for the entire feed. The cache lasts up to 25 seconds. Never return targets, raw errors, credentials, incident messages or other tenants.

All ten checks reported live samples. Validated the aggregate query read-only, Go vet and race tests without database fixtures, shell syntax, desktop cross-builds and preview build. Deploy the API before web and check /v1/radar and /health. No migration. Keep legacy configuration names, domains, delivery headers and native service identifiers stable. Existing signed-in sessions and packaged desktop releases are unchanged.

## Native agents

The Windows installer registers **down bad Agent** with Windows Service Control Manager. It uses automatic startup, Local Service, a service SID with read and execute access to a protected ProgramData folder, and the Application event log. It collects native host metrics and optional private checks. macOS still uses its per-user LaunchAgent, and Linux keeps the Docker `/install.sh` flow. All three use the same one-time enrollment and report endpoints. Go ingestion keeps the OS field and defaults older reports to Linux. See [agent installation and recovery](https://github.com/shady-labs/downbad-agent).

Go 1.25.12 tests and vet passed on Windows, including native counter collection and cancellation of in-flight reports on service stop and shutdown. Linux amd64 and both desktop architectures built. The Linux installer passed shell syntax verification. Keep the SQL baseline and migrations in LF format as specified by .gitattributes. Race tests require a C compiler.

The Windows x64 build enrolled against a loopback receiver, started through Service Control Manager and delivered a valid Windows host metrics report. The Application log recorded start and stop, and uninstall removed the test service, event source and configuration. Follow-up testing covers the credential ACL from a standard account and reports through sign-out and reboot. Both public Windows downloads from [agent-v1.1.0](https://github.com/shady-labs/cockblock-api/releases/tag/agent-v1.1.0) match the web installer's pins. macOS stays pinned to `agent-v1.0.0`.

## Go-only backend

Go 1.25 now runs the API, scheduler, migration gate, provisioning, smoke checks, deployment rehearsal and tests. The Windows service release is included. PostgreSQL with verified TLS is required locally. No automatic conversion of old SQLite data is provided. See [setup and directory tree](README.md) and [verification](docs/go-migration.md). Do not run local polling against the pilot.

The server switched to Go in f731bc4. This cleanup changes the build tooling and removes the legacy runtime. It needs no SQL, secret, domain, scheduler, frontend or agent release. The production build must validate the frozen baseline, lock the existing ledger as overline_migrator, apply only new migrations and run the restricted role preflight. Keep the prior ready deployment from b18a970 available for rollback.

Local verification passed with Go vet and race tests in both modules, restricted TLS PostgreSQL, migration rollback and repeat runs, synthetic ES256 registration and login, 39 workspace cases, provisioning, enrollment, worker and webhook fixtures. Docker served the same installer checksum as the pilot. Both desktop architectures compiled for Windows and macOS. The read-only deployment check passed against the prior release. The new build goes live through the normal PR workflow. Check the preview, confirm the production SHA and verify worker health beyond 90 seconds after promotion. The full deployment rehearsal writes test data and is reserved for isolated environments.

## History, checks and rollout

- This master branch was filtered from the combined repo by path. Earlier commit IDs changed. The personal repository retains its original history. Start new branches here. Update the root README, HANDOFF, and CHANGELOG for each change set.
- Local tests passed in both repos. Chrome with a disposable database and a virtual passkey verified the two servers together, including sign-in, role changes, workspace visits, demo navigation, the landing page and public status visibility.

## Native Git deployments

Open a PR for each change. Verify the backend and agent Go tests, the preview validation log and the production migration check. Retain the prior deployment for rollback.

Vercel builds merges into `master` for production in `team-shady/cockblock-api`. Other branches get preview URLs. Run the [local checks](CONTRIBUTING.md) before merging. Vercel builds do not run the full test suite. Native production builds run pending migrations. The existing scheduler stays in place. Configure a separate preview database and app origin before testing authenticated requests. Keep pilot credentials out of previews.

## Live pilot routing

Use [overline-pilot.vercel.app](https://overline-pilot.vercel.app) for sign-in, agents, webhooks and public links. The personal Vercel project now serves only routing rules. It sends API, auth, installer, heartbeat, health and internal requests directly to the team API and other requests to the team web project. Merges into either repository’s `master` affect the live pilot.

The existing Supabase database and the single 30-second Cron job are unchanged. Cron still posts to the pilot's /internal/tick. Keep the original pilot origin for passkeys. The restricted database connection, CA and worker token are configured on the production API. Never put them in previews. After a release check /health for both services online, /app, /demo, /status/pilot and /install.sh. Verify the worker heartbeat advances.

For a service regression restore its previous working team deployment. For a routing failure promote the last compatible combined deployment from the personal project's history after checking schema compatibility. Keep one scheduler. The router source is in [the web repository](https://github.com/shady-labs/cockblock/blob/master/deploy/pilot/config.json). To rebuild it, copy only that file to .vercel/output/config.json in an empty directory linked to the personal pilot, set .vercel/output/builds.json to `{"target":"production"}`, stage with `vercel deploy --prebuilt --prod --skip-domain`, test the candidate, then promote it. No router deployment is needed for normal releases.

The [README directory tree](README.md#repository-structure) was checked against tracked paths. Update it when moving components.

## Supabase migration automation

Backend master builds use the Go command in vercel.json to check and apply pending migrations before the API publishes. Preview builds validate files only. See [release instructions](RELEASING.md#supabase-migrations-on-master).

The pilot already has 001–008. Start with 009 and never replay the baseline. The one-time setup transferred the 20 application tables and change_admin function to overline_migrator. Its credentials are scoped to the production API project, including server functions. Keep master access limited to trusted contributors. The runtime role remains separate. A transactional write probe rolled back cleanly and the runtime role cannot access overline_release.applied or insert admin grants.

Check Vercel logs for “Migration checks complete: production” and the applied file list. Verify /health after a release. If a build fails after SQL commits, use a backward-compatible forward migration. Do not rerun setup-migrator.sql on the pilot.
