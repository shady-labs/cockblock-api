## Should I upgrade?

Upgrade if you manage monitors with `downbad.yaml`. Plans now show the old and new target hosts with short fingerprints while hiding URL paths and parameters. Existing login credentials and unchanged configuration continue to work. The monitoring agent is a separate download.

## Before changing an endpoint

1. Run `downbad plan` or `downbad apply --dry-run`. Create a separate monitor if you want to keep all previous checks.
2. To deliberately discard checks, review the existing target and add `replace_from` to that monitor with its exact previous value and monitor ID. Keep secrets out of your configuration.
3. Run `downbad apply --yes` once and verify the next plan is empty. Remove the temporary confirmation. An open automatic incident blocks replacement.

See the [replacement guide](https://github.com/shady-labs/downbad-infra/blob/cli-v1.1.1/docs/cli.md#replacing-a-target) for an example.

## Install and verify

Use the assets below for v1.1.1. The [dashboard installer](https://cockblock.vercel.app/app#developers) stays on the previous verified version until promotion. It requires a recent GitHub CLI to verify the signed checksum manifest. See the [CLI guide](https://github.com/shady-labs/downbad-infra/blob/master/docs/cli.md) for verification and rollback.

| System | Intel / AMD 64-bit | ARM64 |
| --- | --- | --- |
| macOS | downbad-darwin-amd64 | downbad-darwin-arm64 |
| Linux | downbad-linux-amd64 | downbad-linux-arm64 |
| Windows | downbad-windows-amd64.exe | downbad-windows-arm64.exe |

Keep SHA256SUMS and provenance.jsonl together for manual verification. These are GitHub build attestations. The executables do not carry Apple or Microsoft code signatures.

Run `downbad version` and `downbad login`. Check the workspace and requested permissions before approving. Confirm the version is v1.1.1. Revoke access under Connections.
