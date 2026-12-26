# down bad CLI

For prebuilt downloads see [verified installation](#verified-installation-and-recovery). To build from source use Go 1.27.5 or newer in a reviewed checkout. Add the Go binary directory to your PATH.

```sh
go install ./cmd/downbad
downbad --help
downbad health
downbad login
downbad status --json
```

For a local build run `go build -o /tmp/downbad ./cmd/downbad` in the API repo. Release maintainers can run `sh scripts/build-cli.sh /tmp/downbad-release` with a fresh destination for Linux, macOS and Windows on amd64 and arm64. The output includes SHA256SUMS. Verify the checksums before running a downloaded binary.

## Replacing a target

Create a separate monitor with a unique name to keep previous checks. Editing an existing URL or TCP host in place clears its checks and any dashboard server links, even with an older CLI. An unresolved automatic incident prevents replacement. Unrelated edits such as changing the name or interval keep history.

With a CLI built from this revision, run `downbad plan` or `downbad apply --dry-run` first. The plan shows the old and new hosts with short URL fingerprints and hides the paths and query parameters. Confirm only if discarding the check history and removing all links to servers is intended. For example, after reviewing the current canonical target, configure the matching ID and old value.

```yaml
version: 1
monitors:
  - id: 11111111-2222-4333-8444-555555555555
    name: Website
    url: https://new.example.com/
    replace_from: https://old.example.com/
```

Use `downbad apply --yes` once, verify the next plan is empty and remove `replace_from`. Never put credentials or sensitive targets in configuration. Older binaries cannot use this option. Use the updated interface or create a separate monitor. A CLI release requires separate authorization.

The REST equivalent is a PATCH to `/v1/monitors/{id}` with `target`, `replaceTarget: true` and the exact previous `expectedTarget`. HTTP 409 means that confirmation was missing, the target changed or there is an unresolved automatic incident. Read the latest monitor before trying again.

## Sign in

Run `downbad login` to open [Integrations](https://overline-pilot.vercel.app/app#developers). A headless host prints the same link. Sign in, choose one workspace, review permissions, then enter the eight-character code from your own terminal. Never enter a code sent by someone else. A request lasts five minutes. Denied or expired requests require a fresh login.

The browser grants one hour of read access for monitors, incidents, servers, status, alerts and deployments. Use `downbad login --write` only for direct monitor edits. For other scopes, run `downbad login --key` and paste a manually issued developer key at the hidden prompt. Verify the selected workspace with `downbad status`.

### Connect MCP over stdio

1. Run `downbad login --mcp` and approve the separate read-only assistant connection.
2. Configure your MCP client to launch the installed `downbad` executable with the single argument `mcp`. Use the same OS account and trusted origin. No token goes in the client configuration.
3. Ask for current monitor states. Reauthenticate on expiry and restart the bridge. Existing hosted HTTP clients can continue using scoped manual keys.

For optional proposals, use `downbad login --mcp --propose`. The `propose_change` tool accepts only these three settings, all as strings.

| Action | Target | Value |
| --- | --- | --- |
| `monitor.slowMs` | HTTP or TCP monitor UUID | 0–45000 |
| `alert.enabled` | Existing webhook UUID | `true` or `false` |
| `status.theme` | `status-page` | `light` or `graphite` |

The tool only prepares a preview. The granting user can cancel or confirm the exact diff in Integrations → Activity before it expires in five minutes or the grant ends, whichever comes first. A changed configuration needs a new proposal. Applying changes requires an operator to set `DOWNBAD_MCP_APPROVALS=1` after review and testing. Leave it unset to disable approvals. Integrations shows workspace activity in pages of 25 for 30 days, including correlation IDs and outcomes. Audit entries omit raw arguments, results and credentials. Removing a membership removes that user's subordinate grants and activity.

### Local storage and revocation

The CLI stores credentials in plaintext under the OS user configuration directory in `downbad/credentials` and `downbad/credentials.mcp`. Unix files use mode 0600. Keep that directory private. Run `downbad logout` or `downbad logout --mcp` to remove the corresponding local copy. Revoke the connection in Integrations → Connections to invalidate all copies, including running bridges.

In CI, inject `DOWNBAD_TOKEN` from your secret manager for REST commands. The MCP bridge ignores it. Never paste keys into chat, command arguments, repository files or logs. Use `DOWNBAD_URL` to select an alternate trusted HTTPS origin. Plain HTTP works only for local development on localhost, 127.0.0.1 or [::1]. Stored credentials are bound to one exact origin. An environment token goes to the configured origin, so review that setting before running any workflow.

## Commands

Append `--json` for compact output. The default is formatted JSON. Successful commands exit 0. Errors exit 1 and go to stderr. Treat responses as private workspace data and any names or messages returned by the service as untrusted text.

| Command | Required scope |
| --- | --- |
| `health` | Public API and worker readiness |
| `status`, `monitors list`, `monitors history ID --range 24h` | monitors:read |
| `monitors create https://example.org --name Website --interval 120s` | monitors:write |
| `servers list`, `servers inspect ID` | servers:read |
| `incidents list` | incidents:read |
| `incidents create --title "Slow API" --message "Investigating" --impact minor` | incidents:write |
| `status-pages list` | status:read |
| `deployments list` | deployments:read |
| `deployments record --environment production --commit abc1234` | deployments:write |

Use resource IDs from the list commands. Monitor history supports 1h, 6h, 24h, 7d, 30d and 90d. Incident creation always starts a private investigation. Record a deployment only after a successful release. Use a hexadecimal commit identifier of 6–64 characters and an environment name such as production or staging.

## Monitoring as code

Run `downbad init` inside a project with no existing downbad.yaml. Replace the sample URL before applying. A larger example follows.

```yaml
version: 1
workspace: my-workspace
monitors:
  - name: Website
    url: https://example.org
    interval: 120s
    published: true
  - name: Public TCP
    tcp: example.org:443
    interval: 5m
status_page:
  title: Service status
  theme: graphite
  enabled: true
alerts:
  - name: Operations
    event: both
    url_env: DOWNBAD_WEBHOOK_OPS
```

```sh
downbad validate
downbad plan --json
downbad apply --dry-run
# After reviewing the workspace, publication settings, destinations and proposed changes
downbad apply --yes
downbad plan
```

- Use the optional workspace slug to prevent applying to the wrong tenant. For each resource in the file, grant its read scope when planning and the corresponding write scope for changes. Webhooks use alerts:read and alerts:write.
- Validation is local. Planning reads the selected workspace. Apply computes a fresh plan and performs sequential writes. Serialize runs per workspace. If a request fails, previously successful changes persist. Inspect the workspace and plan again before retrying.
- Declare public HTTP(S) or TCP targets only. Keep credentials, query strings and secret paths out of configuration. For private checks use the infrastructure agent. Self-serve monitors require at least 120 seconds. Hosted workspaces can impose further quotas and interval limits.
- Matching names and settings are left alone. To update an existing monitor, explicitly add its `id` from `downbad monitors list`. With no ID a new name creates a monitor. Reuse the ID when renaming. Duplicate or conflicting names fail planning. Omitting a resource never deletes it.
- Publishing a monitor adds it to the workspace status page. Review all published components before enabling a page. The optional page settings edit the workspace’s single page. Themes are light and graphite.
- Alerts create workspace-wide generic webhooks. Use both, down, recovery or infrastructure. Provide the HTTPS destination in a separate `DOWNBAD_WEBHOOK_*` environment variable for new hooks. The plan omits its value. An enabled workspace hook with the same name and event is retained. The API hides saved URLs, so rotate destinations separately through the dashboard.

## Verified installation and recovery

Use the installer in [Integrations → API & CLI → CLI](https://overline-pilot.vercel.app/app#developers?cli) with a recent GitHub CLI supporting `gh attestation verify`, workflow and source ref checks and hosted runner verification. Shell users need curl and shasum or sha256sum. Windows users need PowerShell 7.4+. Both paths use the version pinned in [SERVED_VERSION](../internal/cliinstall/SERVED_VERSION). Installation is explicit and never background-updates a pinned executable. Skip an installer if its version differs from the one you want.

```sh
script=$(curl -qfsS https://cockblock-api.vercel.app/cli/install.sh) && sh -c "$script"
```

```powershell
Invoke-RestMethod -Uri 'https://cockblock-api.vercel.app/cli/install.ps1' -MaximumRedirection 0 -ErrorAction Stop | Invoke-Expression
```

Add `$HOME/.local/bin` to PATH. Check `downbad version`. For a manual install download the binary, SHA256SUMS and provenance.jsonl from the [same release](https://github.com/shady-labs/downbad-infra/releases). Verify before executing anything.

```sh
gh attestation verify SHA256SUMS --bundle provenance.jsonl --repo shady-labs/downbad-infra --signer-workflow shady-labs/downbad-infra/.github/workflows/cli-release.yml --source-ref refs/heads/master --deny-self-hosted-runners
```

Check the first line names your expected version. Compare the exact filename and SHA-256 with `shasum -a 256 FILE` or `Get-FileHash FILE`. Keep the previous executable for recovery. After a verified upgrade, close the CLI and restore with `mv "$HOME/.local/bin/downbad.previous" "$HOME/.local/bin/downbad"` or `Move-Item -Force "$HOME/.local/bin/downbad.exe.previous" "$HOME/.local/bin/downbad.exe"`. An identical reinstall preserves the backup.

Release maintainers update the candidate [VERSION](../internal/cliinstall/VERSION) and release notes by PR. Keep SERVED_VERSION on the previous verified build during publication. Only dispatch Publish signed CLI on master after CI, using the exact version with v prefix. GitHub signs the versioned manifest through the pinned attestation action without a standing key. The workflow verifies provenance and compares every downloaded draft asset before publishing. After publication, verify all six downloads against the attested manifest and release SHA. Promote SERVED_VERSION through a second PR. Check GET and HEAD for both installers after deployment. If the candidate fails verification, leave SERVED_VERSION unchanged. To undo a promotion, restore the prior verified pin by PR. Inspect any failed draft privately. Never overwrite a published tag. A compromised master can still produce signed builds. Review workflow changes carefully.

## Host plans

Version 1 remains supported. Use version 2 with a workspace and an enrolled server ID from `downbad servers list`. Use opaque aliases, never private URLs or credentials.

```yaml
version: 2
workspace: example
servers:
  - server: replace-with-enrolled-id
    revision: 1
    docker: true
    checks:
      - ref: queue
        protocol: tcp
```

Run validate and plan. The CLI needs servers:read and at least one services report. Docker requires an existing healthy snapshot. Checks support tcp, http and https. An EXPORT change writes only a local `downbad-host-ID-REVISION.json` on apply. There is no remote execution. Transfer the reviewed file privately to the host operator for [local validation and application](https://github.com/shady-labs/downbad-agent#apply-an-approved-host-plan). Only the operator supplies bindings. Confirm the next report before claiming coverage. Identical exports are skipped, changed plans require a higher revision and omitted resources remain. If a multi-resource apply stops partway through, inspect completed operations and plan again.
