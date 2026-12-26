# Reliability contracts

## Monitor and server links

### Connect & monitor

1. The machine can include `monitorTarget` in `POST /v1/authorization/start`. The response echoes it exactly. Only machine enrollment may propose this field. An older agent can omit it and the user can choose an endpoint in the browser. Host-only enrollment remains unchanged. Keep endpoints out of request URLs, telemetry, agent logs and chat transcripts.
2. The signed-in browser shows the exact endpoint, host and workspace. For `decision: approve`, send `monitorTarget` along with the usual code or proof and workspace. An installer proposal must match exactly. Deny without the endpoint. A proposal alone can never create a check. The browser can close after approval.
3. The API snapshots a matching private monitor and confirms workspace capacity. Only a single active private match qualifies. Public, paused or ambiguous matches require review. The agent receives only the usual one-use install ticket. Its polling scope and permissions stay unchanged.
4. When the approved server has reported and the desktop service has confirmed startup, the API checks the unexpired plan, issuer membership, host and endpoint under transaction locks. It creates a private check due now or reuses a compatible check. It atomically links the server. Existing schedules, notification settings and public pages are unchanged. Existing workspace-wide alert rules may cover new monitors.
5. The request issuer can read progress in the same workspace. `coverage.state` is `waiting`, `linked` or `failed`. Linked coverage includes `monitorId`, `created`, `status` and, when observed, `checkedAt`. Use the actual timestamp for reused checks. The latest check may predate enrollment. Never present a pending or stale reading as current uptime. A failed link includes a safe `error` and leaves the accepted telemetry intact.

Use one canonical public HTTP(S) URL or TCP host and port up to 300 ASCII characters. Use lowercase DNS names or canonical public IP addresses. Bare origins may omit the final slash. Simple paths can include letters, digits, dots, underscores, slashes, tildes and hyphens. Avoid secrets, query strings, fragments, credentials, escapes and private addresses. Normal worker DNS and egress checks still run before any probe.

For an existing reporting server, or after resolving a quota or selection error, use the same dashboard origin and workspace header with `POST /app/api/links` and `{"serverId":"…","expectedName":"api-prod","monitorTarget":"https://example.org/health"}`. A successful 200 response contains `state`, `monitorId` and `created`. Repeating the operation reuses the same active private monitor. Review conflicts before trying again. Never reinstall to recover a missing link.

### Manual links

Monitor checks measure endpoint reachability. Infrastructure reports come from an agent on the selected host. Enrollment creates a server and the request identifies it by `serverId`. Confirm the expected host, workspace and first accepted report before declaring success. Neither a monitor nor a browser approval alone proves that a server is reporting.

- `GET /app/api/links` returns `{"items":[{"monitorId":"…","serverId":"…"}]}` in the signed-in workspace. The empty result is `{"items":[]}`.
- `POST /app/api/links` takes `{"monitorId":"…","serverId":"…","linked":true,"target":"https://example.org/"}`. Use the exact target from the displayed monitor or the empty string for a heartbeat. A mismatched target returns 409. Reload and review the new target before retrying. Keep targets out of logs. To unlink send `{"monitorId":"…","serverId":"…","linked":false}` without the target.
- Send the dashboard origin and one matching `X-Downbad-Workspace` header. Authorized admin visits use the existing audited workspace path. Repeating either change returns 204. Unknown or out-of-workspace resources return 404.
- A server may serve multiple endpoints and an endpoint may use multiple servers. Choose pairs explicitly. Linking never creates a check, grants access, merges alerts or publishes a server. No bearer, public or MCP read includes these pairs.
- Renaming or pausing keeps links. Unlinking preserves both resources and histories. Deleting either resource removes its links. Confirming a target replacement discards that monitor’s checks and links in one transaction. Recheck which hosts serve a new target before linking it.

## Evidence and freshness

Monitor reads, linked components and public status responses distinguish `checkedAt` (Unix milliseconds) from `updatedAt` (page generation time). A reading becomes `stale` after `intervalSeconds` plus 90 seconds. A paused monitor is `paused`, a monitor awaiting its first reading is `pending` and a standalone component is `manual`. A recent measurement is `fresh`. The observed state remains separate so an outage stays visible even if checking stops.

Private analytics and public time windows return `since` and `observed` for the earliest and latest actual samples. The window ends at `until`. Empty intervals contribute no pass or failure. Use the sample count with uptime. The span between the first and last reading does not guarantee continuous coverage.

Server reports accept optional `dockerAgeSeconds`, `dockerComplete`, `dockerLimit`, `checksComplete`, `dockerIssue` and `checksIssue` under `services`. Keep older reports valid. Missing quality metadata means unknown. The API derives `dockerObservedAt` from bounded age and server receipt time. Docker snapshots over 150 seconds old are stale. Complete private checks get a server-side `checksObservedAt`. Report labels and quality only. Private destinations remain local.

Dashboard clients should use the newest sample. Only scoped MCP inventory tools expose their corresponding collector fields. The tools label unknown, stale, partial or fresh evidence, including Docker disabled as off. Stale rows provide context only. An omitted failed check or unhealthy container stays unresolved until reliable evidence for the same name returns. After permanently retiring a failing service, review the affected subscription rather than assuming it recovered. Fresh host metrics still evaluate independently.

## Delivery and worker progress

Automatic webhook deliveries are processed in transition order per subscription and monitored resource. A failed attempt can delay a newer event until the previous delivery succeeds or exhausts four attempts. Unrelated resources remain independent. Disable retires queued retries as `cancelled` in delivery history. Requests already claimed by a worker can finish. Explicit test sends still work. Receivers should deduplicate by delivery ID.

Operator-only overview settings use Unix milliseconds. Public health still checks worker liveness. Inspect the admin overview if results fall behind.

| Setting | Interpretation and recovery |
| --- | --- |
| heartbeat | Scheduler liveness. The scheduled threshold is 90 seconds and the daemon threshold is 30 seconds. |
| completed | Last successful finished cycle. Compare against heartbeat. Inspect active work when it lags more than 90 seconds. Successful idle cycles count. |
| overdue | Number of unpaused checks over 90 seconds past due. Returns to zero when scheduling catches up. |
| oldest_due | Oldest due time among queued notifications, including claims in progress. Null when none are due. Investigate delays over 90 seconds. |
| last_failure | Most recent recorded cycle or task processing error within 15 minutes. Clears with time. Probe outages and ordinary receiver retries are customer results, not worker errors. |

## Enrollment and backup credentials

Machine polling keeps its existing state. Additive `enrollmentState` distinguishes pending approval, unclaimed, claimed without a sample, active and failed. A request can expire even when the machine completed setup. Check Infrastructure before restarting. An expired registration can be cleared only if its original install digest is still present and the server has no history after 15 minutes. POST `/app/api/servers/{id}/recover` with `expectedName` and the workspace assertion. One winner returns 204 and frees quota. A conflict returns 409. Legacy rows without proof of an unused ticket are ineligible. Never infer identity from hostname alone.

At the canonical browser origin, signed-in users POST under `/app/auth/passkeys/`. Use `list` for creation dates only, then `options` to start a fresh assertion with a registered credential. Submit the assertion to `register` to request a new discoverable credential. Send the creation response to `verify`. Both ceremonies require user verification. Challenges expire after five minutes, are bound to the same session and user, and are consumed once. Cancellation leaves existing keys untouched. Start again for HTTP 400, sign in again for 401 and check the current account for 403. HTTP 409 can indicate a changed, duplicate or eighth existing key. Successful additions are audited without passkey material. No removal or weaker recovery route is available.

## Agent lifecycle

Migration 016 adds three fields on each existing server. No process runs on a machine as a result of applying SQL. Agents older than v1.4.0 need a one-time local setup to schedule the helper. The host keeps its current identity and history. Removing the server revokes its token, including access to update settings.

### What the host can send

The existing server bearer token selects exactly one machine. The helper and reporter cannot change desired settings. Update URLs, commands, caller-provided server IDs and free-form error messages are outside the contract.

- `POST /v1/agent/report` keeps the existing body and 204 response. A versioned agent sends `Downbad-Agent: {"version":"v1.4.0","kind":"windows"}`. Supported kinds are `windows`, `macos`, `linux` and `docker`. An accepted headerless sample clears previous version evidence. Rejected or rate-limited reports leave it untouched.
- `GET /v1/agent/updates` returns `automatic`, `pin`, `windowUTC`, `checkId`, `version` and `reportedAt`. Before the first report the last two are an empty string and zero. A legacy sample has a time but no version. This lets a helper bootstrap an older installation.
- `POST /v1/agent/updates` replaces helper status and returns 204. Send `managed` (boolean), `kind` and `state` with optional `latest`, `checkedAt`, `updatedAt` and acknowledged `checkId`. States are `idle`, `checking`, `current`, `available`, `scheduled`, `updating`, `failed` and `rolled_back`. Acknowledgement and helper observations do not refresh telemetry or change policy. All times and check IDs are Unix milliseconds.

### What the dashboard can change

The signed-in workspace sees `updatePolicy` and, when present, `agent` in `GET /app/api/servers`. These fields stay off public pages and the workspace bearer inventory. Send the workspace assertion and browser session to `POST /app/api/servers/{id}/updates`. The response contains the saved policy. A host must report `managed: true` before changes are allowed.

- Send `{"automatic":true,"pin":"","windowUTC":""}` for the defaults. Empty pin follows stable releases. A nonempty pin must be a canonical stable `vX.Y.Z` tag at or above the reported version. The host verifies actual releases independently. An empty window is unrestricted. Otherwise choose two UTC times at least five minutes apart, such as `23:00-02:00`. Overnight windows are supported.
- Send `{"check":true}` separately to request a check on the next helper poll. The policy keeps the latest request ID across acknowledgements and setting changes. A second request within one minute returns 429. A missing local helper, unknown version for pinning or requested downgrade returns 409.

Deploy the API first. Rolling back the executable leaves migration 016 in place. An older API can continue ingesting samples but cannot update version metadata. Pause managed updates before a planned rollback and wait for a fresh versioned sample after restoring service before relying on version evidence.
