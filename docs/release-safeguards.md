# Release safeguards

Use this checklist across downbad-infra, downbad-interface, downbad-agent and downbad-skills. Record sensitive evidence in the maintainer's private review notes. Public PRs should contain only sanitized results and reproducible checks.

1. Record the exact head SHA, base branch, reviewer and affected artifacts. Check effective rules on master, including organization rulesets. Confirm PR-only changes and protection against branch deletion and force pushes. Do not change enforcement while inspecting it.
2. For each repository check Secret Protection, push protection, Dependabot alerts, security updates, version update schedules and private vulnerability reporting separately. A schedule file alone does not verify alerts. Record unavailable checks as unknown. Assign an owner and follow-up for every exception.
3. Follow [the reporting policy](../SECURITY.md). Use a synthetic case with a unique reference and no customer or credential data. Confirm receipt, retest ownership and a private reply path with the maintainer. Never open a public test vulnerability.
4. Check the impacted paths and test output at the final revision. Verify the deployed source, scoped reads, denial and old-client compatibility. Use isolated fixtures for state changes. Keep independent review, current check results, deployment evidence and rollback plans together.
5. Record separate decisions for shipping safeguards and expanding permissions. A passing release does not authorize delegated writes or new collection. Hold the affected release on a failed mandatory check. Recheck all changed revisions before merging.

## Rehearsal for migration 011

Use a reviewed, local pre-011 revision with migrations through 010 in an isolated clone. With Docker and OpenSSL 3, run `PREVIOUS_API_REF=19cd467 bash scripts/test-postgres.sh`. The optional path runs code from the named revision. Use only a trusted local commit. Normal CI uses the current checkout.

The fixture verifies workspace isolation, runtime role restrictions, CLI rotation, MCP, agent claims and session binding before and after migration. It reruns the earlier identity, developer and worker tests against the upgraded database and checks the historical audit entry. This simulates application rollback while retaining SQL. It does not roll back production or test live passkeys.

Deploy the compatible API first. Verify the Vercel SHA, migration list, runtime preflight, signed-out behavior and worker health after 90 seconds. Then deploy the browser changes. If needed restore the prior web client before the earlier API. See [audit compatibility](audit.md) and correct any schema problem with a forward migration.
