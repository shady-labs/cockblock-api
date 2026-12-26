# Changelog

## Unreleased

- Add an opt-in synthetic radar encoder, loopback HTTP and refresh baseline with allocation counts. Record the rejected serialized-cache experiment; retain the existing runtime cache and response behavior.

- Support single-location HTTP checks with signed remote observations and separate coverage gaps. See [HTTP locations](https://github.com/shady-labs/downbad-infra/issues/125).

- On opening, reopening or pushing to a PR, warn when the handoff, README or changelog lacks an update.

- Add a shared PR handoff for ongoing work, pending checks and decisions across repos.

- Link the team briefing to the live delivery board and flag the pending India probe decision.

- Give all six transactional email types the down bad header, a prominent action and a plain-text fallback. Show the actual verification deadline in UTC.

- Allow verified email alerts during a live God Mode visit. Require the visited workspace and audit management requests before dispatch.

- Add private, verified email recipients and per-server or per-monitor rules, sustained thresholds, cooldowns, recovery, tests and redacted history. Deliver with Brevo under bounded retry and daily quotas. Keep webhook destinations and developer access separate.

- Serve the signed v1.5.0 stable manifest and matching Linux installer. Keep existing update preferences and browser entry for older agents.

- Approve one optional uptime check with host enrollment. Create or reuse a private check and link it once server reporting is verified. Existing hosts can add coverage without reinstalling. Verify the endpoint observation separately.

- Link existing endpoint monitors and servers privately in the dashboard. Linking stops if the selected target has changed. Unlinking keeps both histories. Replacing a monitor target clears its server links along with old checks.

- Add per-machine update preferences and check requests in Infrastructure. The agent can report its version and updater status separately. Older agents keep reporting without a reinstall.

- Serve the verified v1.4.0 Linux installer with scheduled signed updates on new hosts. Existing machines require a local opt-in. The standalone CLI remains on v1.1.2.

- Upgrade go-webauthn to v0.18.2, use its built-in verifier for existing passkeys and resume monthly WebAuthn updates.
- Build with Go 1.27.5. Resume URL parser and terminal updates after migrating the parser module and checking saved target identity.

- Protect monitor history during target edits, including CLI plans and legacy clients. Active automatic incidents block replacement.
- Show delayed checks and partial infrastructure evidence. Order webhook retries and cancel pending automatic deliveries when their subscription is disabled.
- Track completed worker cycles and processing delays in the administrator overview.
- Allow signed-in users to add a backup passkey with fresh verification and clear only expired, unclaimed machine registrations.


- Desktop enrollment can verify the local machine without typing a code. The approving user can track installation through the first report. Code-based enrollment remains available for headless hosts and older clients.

- MCP asks assistants to use native choices before submitting a proposal, with explicit chat consent when choices are unavailable. The person who connected the assistant still reviews changes in the browser.

- Allow one browser-approved machine enrollment and verify the first report without a developer key.

- Add browser grants, scoped proposal review and 30-day redacted activity, signed CLI installation, local host plan export and verified GitHub and Vercel deployment events.

- Check dashboard workspace assertions, restrict report fields, record administrative decisions and rehearse a prior API against migration 011. Document consent for future optional telemetry.

- Summarize sprint progress by epic and expand individual tasks on request or when they need attention.

- Align the production migration guard with the current GitHub source, `shady-labs/downbad-infra` on `master`.

- Document [sprint delivery](AGENTS.md#sprint-delivery) with cross-repository epics, dependencies and verification before closing issues.

- Restore GitHub Actions checks on pull requests and master.

- Serve the same Linux installer from the pinned downbad-agent v1.1.1 module. Client development and future releases move to [downbad-agent](https://github.com/shady-labs/downbad-agent). Existing installs continue unchanged.

- Add scoped developer access, audit events, deployment history, the down bad CLI, monitoring as code, OpenAPI and 14 read-only MCP tools. Migration 010 is additive.

- Add monitor latency percentiles, public uptime windows and server history with bounded raw, five-minute, hourly and daily retention in migration 009.

- Add hourly, six-hour and daily radar history with per-interval latency, availability and worst state.

- Keep HTTP and TCP checks on their scheduled cadence, expose the next due time and server clock on radar and shorten the feed cache to eight seconds.

- Expose effective monitor visibility on authenticated reads. Share radar selection across queries and remove duplicate startup and session paths.

- Document Go package ownership, native agents, fixture safety and the production migration gate in AGENTS.md alongside the shared branch, verification and release workflow.

- Add a read-only pilot radar feed with recent checks, observed availability and outage times. Use lowercase down bad in product text.

### Changed

- Use Go for builds, transactional Supabase releases, provisioning, deployment checks and tests. Remove the JavaScript server, package dependencies and local SQLite mode. Local development now requires PostgreSQL. Compose runs a single Go API and worker process.

- Windows agents install as **down bad Agent**, an automatic Windows service that continues reporting after sign-out. It uses Local Service, a protected ProgramData folder and the Windows Application log. The Windows build collects native host metrics and private checks. Docker discovery continues on Linux and macOS.

### Go runtime

- Compile from Vercel source archives without a local Git directory.

- Serve the PostgreSQL API, scheduled monitoring, webhook delivery, browser accounts, admin and agent traffic from Go.
- Keep the existing production migration check and add a restricted-role preflight. No schema migration is needed.
- Add Node comparison suites and Chrome passkey cutover tests. Preserve the existing agent installer and credential formats.

### Removed

- Removed the failing GitHub Actions test and release workflow. Vercel still runs previews, production builds and Supabase migrations.

### Added

- Native Windows and macOS agents for x64 and ARM64 with host metrics and private checks. The API accepts OS labels and treats older reports as Linux.

- Ported service discovery, worker readiness, public status feeds, heartbeat ingestion, browser session discovery, and session-scoped monitor reads to Go.
- Expanded PostgreSQL parity verification to 35 HTTP cases in local and scheduled configurations, plus heartbeat row and lease checks.
- Added Lakshay’s ordered takeover checklist for writes, passkeys, agent intake, worker execution, and the Vercel cutover.

- Added a PostgreSQL-backed Go implementation of the three workspace-key monitor read endpoints, with Node-versus-Go contract tests.
- Added a Go outbox dispatcher and lease-fenced PostgreSQL repository. The dispatcher is exercised with an injected transport, and the Go scheduler consumes the same queue.
- Documented which API modules can migrate without consumer changes and established the README, HANDOFF, and changelog update rule for every change.
