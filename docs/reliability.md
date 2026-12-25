# Reliability contracts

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
