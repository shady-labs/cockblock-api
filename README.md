# down bad API

[Current priorities and pending decisions](HANDOFF.md#current-priorities-and-pending-decisions) · [Live delivery board](https://github.com/orgs/shady-labs/projects/1/views/2) · [Roadmap](https://github.com/shady-labs/downbad-interface/blob/master/IDEAS.md)

See the [HTTP location guide](docs/http-locations.md) for optional Mumbai and Singapore probes, the US East default, authenticated deployment, capacity limits, verification and rollback. Migration 020 records historical evidence separately from current settings.

For work still on a branch, check the [open PRs](https://github.com/shady-labs/downbad-infra/pulls) and their [parallel work notes](AGENTS.md#keep-parallel-work-visible).

On PRs to master, **Check handoff and docs (advisory)** warns in the Checks tab if HANDOFF.md, README.md or CHANGELOG.md lacks added lines. Opening, reopening or pushing to the PR runs it. Description edits alone do not. The check reviews the cumulative diff and leaves merging available.

The Go sender embeds the [alert template](internal/emaildelivery/alert.html). Branding uses versioned PNGs under the app origin. Delivery links, workspace information and the verification deadline remain readable without images.

## Sprint 4.10 · Email alerts

In **Alerts → Create alert → Email**, add verified recipients, choose individual servers or uptime monitors, and configure thresholds, cooldown and recovery. The Go worker handles Brevo delivery separately from webhooks. The [operator guide](docs/email-alerts.md) covers production activation, limits, consent, testing and rollback. Email is disabled without sender settings. No new agent, CLI, MCP or bearer API access is required.

The bundled installer and stable update manifest track [agent v1.5.0](https://github.com/shady-labs/downbad-agent/releases/tag/v1.5.0). During a new enrollment the agent can propose the approved public endpoint for review. An update alone never adds a monitor. To add one to a reporting server use **Add uptime coverage**.

God Mode can manage email rules in the workspace being visited. The API logs write requests before dispatch and requires each recipient to verify their own address.

## Sprint 4.9 · Connect & monitor

Want machine metrics **and** uptime? Review the server, workspace and one public URL or TCP endpoint together in the browser. The API waits for that host’s first accepted report and desktop startup where required. It then creates a private check or reuses an active private match and links the two records. You can close the approval page after confirming. The server finishes the work. No assistant login or API key is required.

New checks are due immediately, then run every two minutes in self-serve workspaces and every minute elsewhere. Existing checks keep their settings. Wait for a timestamped check result to verify uptime. If a conflict prevents linking, use the existing host in Infrastructure after you resolve it. [Setup contract and recovery](docs/reliability.md#connect--monitor).

## Reliable monitoring and setup

- [Replacing a target](docs/cli.md#replacing-a-target) requires deliberate confirmation. Create a separate monitor to keep history.
- [Reading status and infrastructure](docs/reliability.md) covers sample age, coverage gaps, alert order and worker diagnostics.
- From a signed-in browser, add a backup passkey while you still have a working one. You must verify your existing passkey first. There is no password reset if you lose every passkey.
- If a machine never registers, wait for the expired setup action in Infrastructure. Confirm the workspace, exact server ID and name before clearing the unused installation. A fresh setup requires new approval. Never delete a reporting machine to repair its connection.


### CLI releases

[VERSION](internal/cliinstall/VERSION) selects the next CLI build. [SERVED_VERSION](internal/cliinstall/SERVED_VERSION) controls both hosted installers and their availability checks. Only promote a version after [release verification](docs/cli.md#verified-installation-and-recovery). Existing CLI installations never update automatically.

## Assistant approvals

MCP asks assistants to use native choices before submitting a proposal, with explicit chat consent when choices are unavailable. The person who connected the assistant still reviews changes in the browser.

## Connect a machine

Decide what to watch before [starting setup](https://cockblock.vercel.app/#ai). Add a monitor to check a URL or TCP endpoint. For CPU, memory, disk or network metrics, run the agent **on the intended machine**. For a remote server such as an EC2 instance, confirm the exact host and use an authorized session there. Sign up if you are new. You can approve the remote request from a different device. Verify the hostname, OS and workspace and explicitly approve in your browser within five minutes. Windows and macOS use native services. Linux uses Docker. The agent keeps reporting when you close the browser. This does not connect an assistant. MCP requires its own authorization. A CLI login and an API key are optional for other workflows.

Open Infrastructure in the workspace you approved and verify the first report from that server. For both kinds of monitoring use Connect & monitor. If the host already reports, add coverage there or [link an existing check](docs/reliability.md#monitor-and-server-links). If a teammate changes the target while you are choosing a server, reload and review the new target before linking. Each side keeps its own health and alerts. Links are optional and private.

### Agent updates

In **Infrastructure**, choose the machine and check its installed version. Existing agents keep reporting. To enable updates on an older machine, run **Enable updates** once on that host using the command for that server. Keep its current configuration and token private. You do not need to register another server.

Once the host reports a managed updater, you can pause automatic updates, pin a stable version, choose a UTC maintenance window or request a check. The host pulls these preferences. A check request alone does not prove that an installation succeeded. Confirm the new version on a fresh report. See [agent lifecycle](docs/reliability.md#agent-lifecycle) for the API and rollout details.

### Machine authorization contract

1. Start with `POST /v1/authorization/start` and send `client=machine`, `access=enroll`, the host `name` and `platform` (windows, darwin or linux). To propose one public check include `monitorTarget`. The response must echo the exact value. A desktop agent also sends its loopback `port` (integer 1024–65535) and `challenge`, the unpadded base64url SHA-256 digest of its 43-character ASCII proof. Generate the proof from 32 random bytes using unpadded base64url. The response confirms `desktop=true`. Keep the polling verifier private to the agent. Open `/connect#request=<uuid>` with only the opaque request ID.
2. The signed-in browser reads `GET /app/api/developers/requests/{id}`. For combined coverage display and send the reviewed `monitorTarget` on approval. After explicit user approval, post the workspace and decision to that route with either the local proof or the eight-character code. Use the code on headless machines or when local browser access fails. Five incorrect attempts end the request. Keep proofs, codes, tickets, verifiers and tokens out of logs and chat.
3. Poll `POST /v1/authorization/poll` with client, ID and verifier. Approval gives one install ticket for `/v1/agent/claim`. After claim, desktop agents send `progress=running` once the service is running. They can report `progress=failed` if installation fails after receiving the ticket. Wait for `state=reported` before confirming success.
4. The approving user in the same workspace can read progress on the request for up to 15 minutes after ticket issuance. Stages include `approved`, `installing`, `claimed`, `running`, `reported` and `failed`. Desktop completion requires both the local running signal and a stored sample from that exact server. Older clients without a loopback challenge continue to complete on the first sample.

## Browser access and deployment evidence

See the [CLI guide](docs/cli.md) for signed installation, browser login, read-only MCP, local host plans and recovery. Integrations shows connected clients and recent assistant activity. Only an explicit proposal grant and a separate browser approval can apply the three supported changes. Configure [provider events](docs/provider-events.md) separately for each approved project. The API serves installers from internal/cliinstall, routes signed events to internal/features and stores consent and review state in PostgreSQL.

## Release safeguards

See the [cross-repository release checklist](docs/release-safeguards.md), [admin audit semantics](docs/audit.md) and [optional telemetry policy](docs/optional-telemetry.md). Dashboard callers can assert the current workspace using X-Downbad-Workspace. A mismatch returns 403. Older clients may omit the header and always use the session scope.

## Production source

The build checks for GitHub repository `shady-labs/downbad-infra` on `master`. The Vercel project name and Go module path remain unchanged. Review the source guard and its tests before any future repository rename.

## Working on a sprint

Ask your agent for the sprint goal and epic summaries. Ask for a breakdown of any epic when you need its tasks. See [team updates](AGENTS.md#team-updates).

[Sprint epics](https://github.com/orgs/shady-labs/projects/1/views/1) · [All issues](https://github.com/orgs/shady-labs/projects/1/views/2)

Choose an epic for a coordinated release or pick an unblocked child issue to contribute independently. Follow the [sprint delivery procedure](AGENTS.md#sprint-delivery) and link your PR to the relevant issues across repositories.

## Continuous integration

[GitHub Actions](.github/workflows/ci.yml) runs on pull requests to master, pushes to master and manual runs. Go verifies modules and runs vet, the race suite against disposable TLS PostgreSQL, a separate worker cycle, preview compilation and six CLI cross-builds. Run `bash scripts/test-postgres.sh` with Docker and OpenSSL 3 from the repo root to reproduce the database checks. The fixture binds to loopback, applies the 001–008 baseline, then exercises the migration ledger and runtime grants. Vercel alone runs live migration checks and deployment.

## Sprint 4 · Developer access

Create a short-lived key in [Integrations → API & CLI → API keys](https://overline-pilot.vercel.app/app#developers?api). Start with `monitors:read`. Each key is scoped to one membership, shown once, stored as a digest server-side and individually revocable. Keys expire after 1–365 days. Limits are 25 active keys per workspace, 50 issued per day and 120 authenticated requests per minute per key. Keep credentials out of chat, arguments, source control and CI logs.

- [Scoped REST operations](https://cockblock.vercel.app/openapi.json) use a bearer key. Read and write permissions are independent. Scoped keys cannot delete, enroll agents, issue credentials or use platform administration. Legacy workspace keys remain compatible with existing REST automation.
- [MCP setup](https://cockblock.vercel.app/docs#mcp) uses stateless Streamable HTTP at `https://cockblock.vercel.app/mcp`. All 14 tools are read-only. Discovery varies by scope. Tool results omit targets, probe details and free-form incident messages. Treat names and titles as untrusted.
- [CLI and YAML](docs/cli.md) cover interactive login, CI, dry runs, explicit updates and deployment recording. [Skills](https://github.com/shady-labs/downbad-skills) add workflows for coding agents.
- Record a successful release with `downbad deployments record --environment production --commit abc1234` using the actual commit. GET and POST `/v1/deployments` use the corresponding deployments scope. Events are workspace-wide, timestamped on receipt and limited to the latest 500.

Migration 010 adds developer keys, request audit entries and deployment events. Integrations → Activity shows the latest 100 audit entries. Entries record request category, key and time. They do not prove success or store request content.

See [AGENTS.md](AGENTS.md) for Go package ownership, native agents, fixture safety and the production migration gate, local checks and the shared PR workflow.

## Observability

Monitor details accept `GET /v1/monitors/{id}/analytics?range=24h` with 1h, 6h, 24h, 7d, 30d or 90d. Aggregates include counts, mean, minimum, maximum, discrete P95 and P99 plus sparse response buckets. Only completed checks count. Percentiles ignore missing latency. Live uses the existing checks endpoint. Public status snapshots expose availability counts only for published monitors. Use `/status/{slug}/data?history=1` to request the full snapshot.

`GET /v1/servers/{id}/history?range=1h` accepts 1m, 5m, 10m, 15m, 1h, 6h, 24h, 7d, 30d and 90d. The server returns UTC-aligned slots including the current partial interval. Sums and peaks are ordered CPU %, memory %, disk %, inbound kB/s and outbound kB/s. Divide sums by count for averages. Server removal cascades to history.

Migration 009 records numeric history as agents report. Keep the latest 60 inventory reports for live display. The worker prunes raw numeric samples after 24 hours, five-minute totals after seven days, hourly totals after 30 days and daily totals after 90 days. Existing monitor retention stays at 90 days. No agent update or historical backfill is required.

**Public radar** uses GET /v1/radar. It returns the latest 24 observations, check-based uptime over 1, 7, 30 and 90 days and up to 12 automatic outage intervals per selected pilot monitor. Missing history stays empty. The response includes `serverTime` and each monitor’s `nextDue` in Unix milliseconds. The feed caches readings for eight seconds per warm instance. The server clock advances on every request. A due time is a scheduling target, never proof of a new reading. Only the exact pilot entries in `internal/postgres/radar.go` are shared. Protect private checks by keeping them off this list.

The opt-in synthetic baseline in `internal/service/radar_benchmark_test.go` measures encoding, serial loopback HTTP and refresh work without a database. Run `RADAR_HTTP_SAMPLE=1 go test ./internal/service -run '^TestRadarHTTPBaseline$' -count=1 -v` for three bounded HTTP samples, or `go test ./internal/service -run '^$' -bench '^BenchmarkRadar(Encoder|Mixed)$' -benchmem -benchtime=1s -count=3` for allocations and handler work. Its clock-controlled reference is frozen at `ac3781e`; check it against the runtime handler before future comparisons. The 143,129-byte full fixture matches the historical monitor and bucket counts, not the original fixture bytes. A serialized-cache experiment improved warm responses but failed a refresh guardrail; no runtime optimization is retained. See [the local experiment evidence](HANDOFF.md#radar-synthetic-baseline--26-dec-2026). This is a narrow contribution to #69, not completion of it or removal of #73's dependency.

HTTP and TCP probes keep their scheduled cadence across probe latency. The worker picks the first future slot and skips missed slots. The existing 30-second cron and available worker capacity determine when due probes actually run. Heartbeats retain their own deadlines.

Radar windows include an `until` Unix millisecond timestamp and sparse `buckets` numbered from slot zero (oldest). The rolling 24h, 7d, 30d and 90d windows use 24 hourly, 28 six-hour, 30 daily and 90 daily slots respectively. Slots end at the snapshot time. A check exactly on a boundary belongs to the older slot, including the oldest window cutoff. Each bucket includes total and passing counts, mean recorded latency rounded to milliseconds (null without measurements) and worst observed state. Pending checks are excluded. Degraded checks count as passing. Missing slots have no data. Live keeps the latest 24 individual checks.

Authenticated monitor list and detail reads include `visibility` as `private`, `status`, `radar` or `both`. The stored `published` flag selects status page membership. Disabling the page hides both public surfaces. Pausing a monitor removes it from radar. Allow for the public feed cache when changing visibility.

This repository owns the API, background worker, Supabase migrations and agent ingestion. [downbad-agent](https://github.com/shady-labs/downbad-agent) owns the Linux, Windows and macOS clients and installer packaging. The [web repository](https://github.com/shady-labs/cockblock) owns the dashboard and public HTML. In Infrastructure, choose the target OS and run the one-time enrollment command on that host. Linux uses Docker. Windows uses a native service that starts at boot and keeps running after sign-out. macOS uses a per-user LaunchAgent. The hosted CLI installers now select [v1.1.2](https://github.com/shady-labs/downbad-infra/releases/tag/cli-v1.1.2) with the updated terminal library. The Go 1.27.5 API embeds the unmodified signed [v1.5.0 Linux installer](https://github.com/shady-labs/downbad-agent/releases/tag/v1.5.0). The agent release controls its Docker build independently. The signature and digest test pins the reviewed script. On new hosts the v1.5.0 installer schedules signed stable updates. Linux shell setup needs OpenSSL 3 to verify the host helper and user systemd or cron to schedule it. If scheduling fails, monitoring continues. Set DOWNBAD_AUTO_UPDATE=0 on the installer to opt out locally. See [agent updates](https://github.com/shady-labs/downbad-agent/blob/v1.5.0/README.md#agent-updates) for manual controls and removal. Existing desktop commands still download verified assets from [GitHub Releases](https://github.com/shady-labs/downbad-agent/releases).

## Go API and worker

Use Go 1.27.5 with a migrated PostgreSQL database. Set `OVERLINE_DATABASE_URL` and `OVERLINE_DATABASE_CA` for the restricted runtime login. Set `OVERLINE_APP_ORIGIN` to the exact browser origin. The local default is `http://localhost:3000`. For a dedicated local database without another scheduler, run from the repository root:

```sh
PORT=4388 OVERLINE_LOCAL_WORKER=1 go run .
```

PORT defaults to 4390. Polling is opt-in. On Vercel the existing Supabase schedule calls the protected tick endpoint. The Vercel build records source provenance through the deployment SHA and works without a Git checkout. See the [Go verification guide](docs/go-migration.md), [handoff](HANDOFF.md) and [release guide](RELEASING.md).

### Dependency maintenance

[Dependabot](.github/dependabot.yml) groups monthly Go updates. The URL parser, terminal library and WebAuthn all receive minor and patch updates. Passkeys use go-webauthn v0.18.2 with Go 1.27.5, including verification of stored ML-DSA-44 credentials. Keep the [passkey checks](docs/go-migration.md#verification) and independent review for subsequent updates.

## Local operations

Use a dedicated TLS PostgreSQL database with the [required schema and grants](DEPLOY.md). Local SQLite support has been retired. Existing database files are left untouched and are never imported automatically. Export the settings in .env.example in your shell. Keep secrets out of source control.

    go run ./cmd/provision create acme "Acme"
    go run ./cmd/provision rotate acme

Each command prints a workspace key once. Store it privately and send it as a bearer token for /v1 requests. Rotation invalidates the previous key immediately.

Alternatively, run **docker compose up --build** with a database reachable from the container. Compose runs the API and worker in a single unprivileged container on 127.0.0.1:4388. Only use a dedicated database without Cron. The web client runs separately.

## Repository structure

~~~text
.
├── main.go                  Go HTTP service and optional local worker
├── cmd/
│   ├── downbad/             Native developer CLI and configuration planner
│   ├── build/               API compilation, migration checks and preflight
│   ├── provision/           Create a workspace or rotate its API key
│   ├── smoke/               Read-only release checks
│   └── verify/              Disposable deployment-check workspace test
├── internal/
│   ├── mcp/                 Read-only MCP tools and developer OpenAPI
│   ├── service/             Router and server lifecycle
│   ├── apihttp/             HTTP response helpers
│   ├── identity/            Passkeys, workspaces and administration
│   ├── agents/              Enrollment, telemetry and update policy
│   ├── features/            Monitor, server link, incident, status and webhook operations
│   ├── monitorapi/          Workspace-scoped monitor reads
│   ├── publicapi/           Health, public snapshots and heartbeat ingestion
│   ├── postgres/            Verified TLS pool and data access
│   ├── network/             Destination rules and probe transport
│   ├── emaildelivery/       Brevo messages, quotas, delivery claims and retry policy
│   ├── worker/              Scheduled monitoring and alerts
│   └── outbox/              Webhook dispatch
├── scripts/                 CLI packaging
├── supabase/                SQL history, grants and migration baseline
├── docs/                    Verification and rollout guide
├── Dockerfile               Static Go server image
├── compose.yml              Local API with polling
└── vercel.json              Native Go deployment
~~~

## API reference

| Method and route | Behavior |
| --- | --- |
| `GET, POST /app/api/links` | List, link or unlink records, or create or reuse a check on a reporting host in the dashboard |
| `GET /v1/radar` | Public read-only feed for the curated pilot monitors |
| `GET, POST /v1/servers` | List private server histories or register a server with a name. Creation returns a reporting token once, or a single-use 15-minute code with `"install": true`. |
| `GET /install.sh` | Download the Linux Docker installer with embedded agent build inputs |
| `POST /v1/agent/claim` | Exchange the install code as a bearer credential for a plain-text reporting token. |
| `DELETE /v1/servers/{id}` | Revoke the agent token and delete the server history |
| `POST /v1/agent/report` | Submit host metrics (optional os field accepts linux, windows or darwin) with a server-specific bearer token |
| `GET /health` | Read API and worker readiness |
| `GET /v1/workspace` | Read the authenticated workspace |
| `GET, POST /v1/monitors` | List or create monitors |
| `GET, PATCH, DELETE /v1/monitors/{id}` | Read, edit, pause, resume, or delete a monitor |
| `POST /v1/monitors/{id}/check` | Queue a check, subject to the monitor’s rate limits |
| `GET /v1/monitors/{id}/checks` | Read history with optional `limit` and `before` parameters |
| `POST /heartbeat/{token}` | Record a successful scheduled job |
| `GET, POST /v1/webhooks` | List or create webhook rules. Use `event: "infrastructure"` without a monitor ID for all servers |
| `PATCH, DELETE /v1/webhooks/{id}` | Enable, disable, or delete a rule |
| `POST /v1/webhooks/{id}/test` | Queue a test delivery |
| `GET /v1/deliveries` | Read recent delivery results |
| `GET, POST /v1/incidents` | List incidents or post a manual incident. Use `?published=true` to list incidents eligible for the status page |
| `POST /v1/incidents/{id}/updates` | Add an incident update or resolve it |
| `GET, PATCH /v1/status-page` | Read or edit the page title, description, visibility, and public theme (`light` or `graphite`) |
| `GET, POST /v1/status-page/components` | List manual components and published monitors, or add a manual component |
| `PATCH, DELETE /v1/status-page/components/{id}` | Edit or remove a manual component |
| `GET /status/{slug}` and `GET /status/{slug}/data` | Read the published snapshot with daily samples or the compact JSON feed |

To post a manual incident for the public page, send `title`, `impact`, `state`, `message`, and `published: true`. Optionally send `componentId` for a manual component or `monitorId` for a published monitor. The page must also be enabled for visitors to see it.


## Pull request workflow

GitHub protects `master` for everyone, including admins. Direct pushes, force pushes and deletion of `master` are blocked.

1. Start a short-lived branch from the latest `master`. Use a fork if you lack write access.
2. Run the [local checks](CONTRIBUTING.md), update [HANDOFF.md](HANDOFF.md) before each push and push your branch.
3. Open a pull request into `master`. Describe how you tested the change and review the Vercel preview. A contributor with merge access can merge their own PR without a second approval.
4. Merge on GitHub and verify the [production release](RELEASING.md). GitHub automatically deletes eligible source branches in this repository after merge. Forks control their own cleanup.

Vercel validates migration files in previews. On production builds it applies pending Supabase migrations before publishing the API. A migration failure stops the release.

Vercel handles builds directly through its Git integration. Run the full test suite locally and include the results in your PR.

## Project guides

[Contributing](CONTRIBUTING.md) · [Deployment](DEPLOY.md) · [Releases](RELEASING.md) · [Handoff](HANDOFF.md) · [Security](SECURITY.md) · [MIT](LICENSE)
