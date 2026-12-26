# Private email alerts

## Pilot setup

Use a dedicated [Brevo Free](https://help.brevo.com/hc/en-us/articles/208589409-About-Brevo-s-pricing-plans) account. Finish transactional account activation, then [verify a sender](https://help.brevo.com/hc/en-us/articles/208836149-Create-a-new-sender-From-name-and-From-email) named **down bad**. A free inbox may be rewritten by Brevo. Authenticate a domain before relying on it for production incident response.

1. Under **Settings → SMTP & API → API Keys & MCP**, create a [restricted API key](https://help.brevo.com/hc/en-us/articles/40158277171474-About-API-key-permissions) with **All** on Transactional email and **None** on other resources. This also permits managing transactional data. Keep it out of browsers, repositories, support messages and build output.
2. In the [API project](https://vercel.com/team-shady/cockblock-api/settings/environment-variables) set production-only `BREVO_SENDER_EMAIL` and sensitive `BREVO_API_KEY`. Use the existing HTTPS `OVERLINE_APP_ORIGIN` with no path. Keep previews and local development disconnected. Redeploy the API for changes to take effect. Presence of settings does not validate provider permissions.
3. In [Alerts](https://cockblock.vercel.app/app#alerts), select **Create alert → Email**, choose one server or monitor, add an inbox you control and send verification. Only the intended recipient should open the private link and select **Verify email** within 30 minutes. Confirm the address appears verified, select it, review conditions and save. Use **Send test** once, check the delivery row and confirm receipt in the mailbox. Never use customer inboxes for a rollout test.
4. If verification is delayed, check sender status, provider activity, spam filtering and quota before requesting another link. A resend invalidates the previous link. Test a copy of the verification flow after changing tracking or link policies. Recipients without accounts can ask the workspace operator to remove the rule and address.

## Recognizing a verification email

The subject is **down bad · Confirm email alerts**. The recipient should check the workspace and the UTC expiry, then choose **Review request** and **Verify email** on the site. Only the latest link works. The 30 minutes start when the request is queued. If the request was unexpected, ignore it. A logo alone is never proof of authenticity.

The sender uses the same layout for verifications, tests, outages, infrastructure issues and recoveries. The dashboard action is a text link in both HTML and plain text. The two public PNGs contain no recipient-specific parameters. If they fail to load, check the web release and app origin before retrying any mail. Never share a verification link in logs, screenshots or support messages.

## Scope and consent

The agent continues reporting without modification. Host enrollment never opts someone into email. The signed-in dashboard supports one server, all servers, one monitor or all monitors. Each destination must verify separately per workspace. A verification link confirms an address only. It grants no dashboard session, API access or rule creation. Configure webhooks separately.

The API requires the selected workspace assertion and an active browser session for `/app/api/email-alerts` and its child routes. An active God Mode visit uses `/admin/workspace/{visit}/api/email-alerts` with a single `X-Downbad-Workspace` matching the visited workspace. The session must own the visit and still have administrator access. Write authorization is logged before dispatch with the actor, workspace and operation class. Addresses, IDs from the URL, proof tokens and message bodies stay out of the operation detail. A visit cannot confirm an address. Legacy keys, scoped developer keys, CLI and MCP cannot manage email. Only the one-time POST to `/app/api/email-verification` accepts a confirmation without a session. The link carries its proof in the URL fragment and the server persists a digest. Do not log bodies or private links. Scheduled mail uses one recipient per request. Check names, container identifiers, private URLs, probe output and raw provider errors stay out of notifications. Treat resource names as visible to recipients and the provider.

- List rules, recipients and up to 100 recent attempts with GET. POST to `/recipients` to invite or resend and DELETE an unused recipient by ID.
- POST to `/rules` to create. PATCH a rule by ID to change its enabled state, POST to its `/test` route to queue a test, or DELETE it to remove the rule and its deliveries. To change conditions or recipients, replace the rule. Disable cancels pending retries. A message already handed off cannot be recalled.
- Server rules evaluate the latest report, a reporting gap over 90 seconds, CPU, memory, disk, failed private checks and unhealthy containers when monitored. Resource levels are inclusive percentages. Zero disables a metric. Sustained thresholds use fresh observations over 0–60 minutes. Website checks use the monitor’s confirmed outage state. Recovery can trigger an all-clear with the observed duration. The cooldown of 0–1440 minutes limits repeated problem changes. Unchanged problems do not send every cycle.

## Delivery limits and operations

Migration 019 adds private rule, recipient, state, quota and delivery tables. The existing Go worker processes them in a separate bounded lane alongside webhooks. Keep one scheduler. Verification and tests use the same budget. The pilot reserves at most 300 attempts per UTC day across all workspaces and 60 per workspace, including retries. Other senders on the account can exhaust the provider allowance earlier. At most 20 rules and 10 recipients per workspace. Tests are limited to one request per workspace per minute. Verification is limited to 10 requests per workspace per hour and one per minute and three per hour per address.

Each event has a stable delivery identifier. Retry transient errors up to four total attempts within 15 minutes. An ambiguous timeout can leave the final outcome uncertain. **Accepted** records provider acknowledgement only. It does not prove inbox placement. Review recent failures, including daily limit or expired messages. History is pruned after 30 days and may be removed earlier with a rule or address. Keep an independent alert channel for critical systems.

For a delivery incident disable the affected rules. To stop all sends, remove API credentials and redeploy. Revoke the provider key if compromised. Existing webhooks are independent. Deploy the API with migration 019 first, then web and skills. Roll back web before API and retain additive SQL. Correct schema problems with a forward migration.

## Verification

Run `PREVIOUS_API_REF=3955214a057ef03b000c01336944d2e66bf09d41 bash scripts/test-postgres.sh` from a clone with that commit available. The fixture uses a disposable TLS database, fake provider and synthetic addresses. Check quota, accepted and rejected responses, verification replay, user isolation, disable during retry, sustained breaches, offline reporting, cooldown, recovery and old executable compatibility. Check the web demo and browser fixtures separately. Never add provider credentials to CI.
