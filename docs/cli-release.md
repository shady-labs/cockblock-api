## Should I upgrade?

Upgrade for browser sign-in, separate read-only assistant access and local host plans. Existing scoped keys still work. This release does not replace the monitoring agent.

## Install and verify

Use [Developers](https://cockblock.vercel.app/app#developers) for the installer. It requires a recent GitHub CLI to verify the signed checksum manifest. See the [CLI guide](https://github.com/shady-labs/downbad-infra/blob/master/docs/cli.md) for verification and rollback.

| System | Intel / AMD 64-bit | ARM64 |
| --- | --- | --- |
| macOS | downbad-darwin-amd64 | downbad-darwin-arm64 |
| Linux | downbad-linux-amd64 | downbad-linux-arm64 |
| Windows | downbad-windows-amd64.exe | downbad-windows-arm64.exe |

Keep SHA256SUMS and provenance.jsonl together for manual verification. These are GitHub build attestations. The executables do not carry Apple or Microsoft code signatures.

Run `downbad version` and `downbad login`. Check the workspace and requested permissions before approving. Revoke connections in Developers.
