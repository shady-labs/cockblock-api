# down bad CLI

Use Go 1.25 or newer. Add the Go binary directory to your PATH.

```sh
go install github.com/shady-labs/cockblock-api/cmd/downbad@latest
downbad --help
downbad health
downbad login
downbad status --json
```

For a local build run `go build -o /tmp/downbad ./cmd/downbad` in the API repo. Release maintainers can run `sh scripts/build-cli.sh /tmp/downbad-release` with a fresh destination for Linux, macOS and Windows on amd64 and arm64. The output includes SHA256SUMS. Verify the checksums before running a downloaded binary.

## Sign in

`downbad login` opens [Developers](https://overline-pilot.vercel.app/app#developers) in the browser and prints the URL for headless hosts. Sign in, confirm your workspace, create a short-lived key with only the scopes needed and paste it at the hidden terminal prompt. The CLI verifies the key against that workspace and stores it in plaintext in your OS user configuration directory under `downbad/credentials`. On Unix the file mode is 0600. Keep your account and configuration directory private. `downbad logout` removes that local copy. Revoke the key in Developers to invalidate all copies.

In CI, inject `DOWNBAD_TOKEN` from your secret manager to override stored credentials. Never paste keys into chat, command arguments, repository files or logs. Use `DOWNBAD_URL` to select an alternate trusted HTTPS origin. Plain HTTP works only for local development on localhost, 127.0.0.1 or [::1]. Stored credentials are bound to one exact origin. An environment token goes to the configured origin, so review that setting before running any workflow.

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
