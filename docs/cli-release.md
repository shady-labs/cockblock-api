## Should I upgrade?

This maintenance release builds the CLI with Go 1.27.5 and updates its terminal library. You can keep your existing sign-in and configuration. Use the installer or replace your CLI binary to upgrade. The monitoring agent is a separate download.

## What to check

Run `downbad version` and `downbad status`. If you manage monitors through `downbad.yaml`, run `downbad plan` before changing an endpoint. The [target replacement guide](https://github.com/shady-labs/downbad-infra/blob/cli-v1.1.2/docs/cli.md#replacing-a-target) covers explicit confirmation and preserving existing checks.

## Install and verify

Use the assets below for v1.1.2. The [dashboard installer](https://cockblock.vercel.app/app#developers) stays on the previous verified version until promotion. It requires a recent GitHub CLI to verify the signed checksum manifest. See the [CLI guide](https://github.com/shady-labs/downbad-infra/blob/master/docs/cli.md) for verification and rollback.

| System | Intel / AMD 64-bit | ARM64 |
| --- | --- | --- |
| macOS | downbad-darwin-amd64 | downbad-darwin-arm64 |
| Linux | downbad-linux-amd64 | downbad-linux-arm64 |
| Windows | downbad-windows-amd64.exe | downbad-windows-arm64.exe |

Keep SHA256SUMS and provenance.jsonl together for manual verification. These are GitHub build attestations. The executables do not carry Apple or Microsoft code signatures.

For a new installation, run `downbad login`. Check the workspace and requested permissions before approving. Revoke access under Connections.
