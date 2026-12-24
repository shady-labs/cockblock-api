# Overline API

Overline’s API, background worker, Supabase migrations and [Linux, Windows and macOS agent](agent/README.md). The [web repository](https://github.com/shady-labs/cockblock) owns the dashboard and public HTML. In Infrastructure, choose the target OS and run the one-time enrollment command on that host. Linux uses Docker. Windows uses a native service that starts at boot and keeps running after sign-out. macOS uses a per-user LaunchAgent. Native builds come from [GitHub Releases](https://github.com/shady-labs/cockblock-api/releases).

## Go migration

The branch implements API readiness, public status feeds, heartbeat ingestion, dashboard session discovery, monitor reads with bearer or session credentials, and a tested PostgreSQL outbox dispatcher. Start with [Lakshay’s takeover checklist](HANDOFF.md#lakshay--go-takeover) and [the compatibility guide](docs/go-migration.md). [CHANGELOG.md](CHANGELOG.md) tracks changes.

Run the Go comparison server with Go 1.25 and a disposable PostgreSQL database with migrations 001–008 applied. Set `OVERLINE_DATABASE_URL` and `OVERLINE_DATABASE_CA` as for Node, and set `OVERLINE_APP_ORIGIN` to match the reference API when testing session cookies.

```sh
go build -o /tmp/cockblock-api-go ./cmd/api-go
/tmp/cockblock-api-go
```

Go listens on `127.0.0.1:4390` by default. Node remains the full application on port 4388. To compare both implementations, set `OVERLINE_GO_TEST_DATABASE_URL` to a migrated loopback database named `cockblock_go_test…` and run `node scripts/verify-go-contract.mjs /tmp/cockblock-api-go`. The harness creates and removes disposable fixtures. Set `OVERLINE_APP_ORIGIN` to an HTTPS origin and `OVERLINE_TICK_SECRET` to a local test marker to exercise the production cookie name and scheduled readiness window.

## Run locally

Use Node.js 24 and Go 1.25. For a local SQLite workspace run

```sh
npm ci --ignore-scripts
npm test
go -C agent test -race ./...
npm start
```

Visit [health](http://127.0.0.1:4388/health). Run `npm run provision -- create acme "Acme"` in a second terminal. Store the returned workspace key privately and use it as a bearer token for `/v1`. The SQLite mode supports the API, checks and status data. Passkeys, admin and dashboard sessions require PostgreSQL.

For the full stack follow [database setup](DEPLOY.md). Copy `.env.example` to `.env.local`, set the restricted runtime connection, CA and web origin, then run `node --env-file=.env.local start.mjs`. The default browser origin is `http://localhost:3000`. Run the web project separately. The combined local launcher runs the worker. The separate `npm run api` and `npm run worker` commands support API-only installations. Use a single scheduler per installation.

## Repository structure

```text
cockblock-api/
├── cmd/api-go/                   # Go comparison server
├── internal/                     # Go API contracts, PostgreSQL and outbox
├── docs/go-migration.md          # Parity checks and cutover guide
├── src/
│   ├── index.mjs                    # Vercel API and protected scheduler endpoint
│   ├── modules/                     # Feature routes and services
│   │   ├── admin/                   # routes.mjs, service.mjs
│   │   ├── alerts/                  # routes.mjs
│   │   ├── audit/                   # writer.mjs
│   │   ├── auth/                    # routes.mjs, service.mjs
│   │   ├── incidents/               # routes.mjs
│   │   ├── infrastructure/          # alerts.mjs, routes.mjs
│   │   ├── monitors/                # routes.mjs
│   │   ├── status-pages/            # routes.mjs
│   │   ├── users/                   # access.mjs
│   │   └── workspaces/              # routes.mjs
│   ├── database/
│   │   ├── runtime.mjs              # Storage selection
│   │   ├── postgres/                # Driver, queries, registry and public status data
│   │   └── sqlite/                  # Local storage
│   ├── workers/                     # Scheduler, monitor checks and notification retries
│   ├── lib/
│   │   └── http.mjs                 # HTTP responses and request validation
│   └── network.mjs                  # Network probes and webhook delivery
├── agent/                           # Cross-platform agent
│   ├── main.go                      # Linux host metrics
│   ├── desktop.go                   # Native Windows and macOS metrics
│   ├── install_desktop.go           # User installation and enrollment
│   ├── start_windows.go             # Windows service registration and lifecycle
│   ├── start_darwin.go              # macOS LaunchAgent
│   ├── report.go                    # Shared report format and transport
│   ├── services.go                  # Docker inventory and private checks
│   ├── install.sh                   # One-line installation
│   ├── Dockerfile                   # Agent image
│   └── README.md                    # Setup and troubleshooting
├── supabase/
│   ├── migrations/                  # Ordered SQL migrations
│   ├── baseline.sha256              # Checksums for migrations 001–008
│   ├── setup-migrator.sql           # One-time migration role and ledger setup
│   └── pilot.sql                    # Initial pilot setup
├── api.mjs                          # API routing, installer and heartbeat endpoints
├── start.mjs                        # Local API and worker launcher
├── provision.mjs                    # Workspace provisioning and key rotation
├── scripts/                         # Migration runner and release checks
├── tests/                           # Account, migration and service tests
├── .github/                         # Contribution templates, code owners and Dependabot
├── .env.example                     # Local configuration template
└── HANDOFF.md                       # Project state and next steps
```

## API reference

| Method and route | Behavior |
| --- | --- |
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
