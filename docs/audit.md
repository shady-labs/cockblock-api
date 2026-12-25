# Platform administration audit

The administrative activity feed records authenticated access decisions. Only a current platform administrator with a fresh passkey session can read `/admin/overview`. Workspace membership, a workspace key or a developer credential alone confers no access.

## What an event means

| Operation | Target | Successful decision |
| --- | --- | --- |
| Capacity | Accounts | Account limit committed |
| Suspend, restore, revoke sessions | User ID | Account or session change committed |
| Grant or revoke administrator | User ID | Owner-only role change committed |
| Workspace policy | Workspace slug | Limits and feature flags committed |
| Enter and exit | Workspace slug | Visit created or removed |
| Workspace request | Workspace slug | Visit authorized to reach the feature router |

Events retain an actor ID independent of the account row, a fixed action, target, bounded detail, Unix time in milliseconds and a decision. The overview derives the workspace from workspace-scoped actions. It resolves the actor's current handle when available. A removed account has a null handle and its original ID. Authorized writes record the decision in the same transaction as the change. A workspace request records authorization before dispatch. Its outcome is `authorized` even when a downstream operation fails. Other committed changes have outcome `applied`.

After an administrator transaction returns a 401 or 403, the handler resolves the live session again and records `deny` with outcome `rejected`. Unknown targets get a placeholder. A request with no live identity creates no attributed event. Malformed requests, origin checks, ordinary reads, validation failures, database faults and no-op exits are outside this decision log. A lost database connection can prevent an event from being recorded. No audit error grants access.

Details are restricted to an account handle, policy values, an allowlisted route class, a fixed denial message or an empty string. Never include request bodies, headers, credentials, visit IDs or raw error strings. Existing historical rows may predate route classification. Limit access to the database and keep sensitive evidence private.

## Offboarding and retention

Revoke the role first, confirm existing visits have ended, then suspend the account or revoke remaining sessions as appropriate. Role removal alone preserves ordinary membership. Verify that the former administrator cannot read the feed and that the original actor ID remains visible in the restricted record. A new account with the same handle must have a different ID.

The dashboard shows up to 100 recent decisions within 90 days. This visibility window does not delete evidence. Audit rows persist after account removal and remain in storage until a database owner applies an approved retention policy. The application role has read and append permissions only. This is an application activity log, with no independent guarantee of tamper resistance against a compromised database operator.

## Release and rollback

Run `bash scripts/test-postgres.sh` against the disposable TLS fixture. `TestAccountAndAdminLifecycle` exercises owner and non-owner decisions, denied reads, removed identities, visibility expiry and runtime permissions. `TestVisitOperation` checks route minimization.

Apply migration 011 before serving this version. The existing owner-only SQL function and previous API omit the decision column and receive its `allow` default. If rollback is necessary, retain the schema and verify the prior API against a disposable migrated database. Confirm the ledger survives, that unauthorized access remains denied and that the worker remains healthy. Older clients can still display the denial detail. The previous server does not record new denials or enforce the dashboard visibility window.
