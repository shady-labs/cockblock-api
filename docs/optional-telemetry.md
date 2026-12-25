# Optional security telemetry

All optional security sources start off. No HTTP route currently grants consent or stores these signals. The [Go policy](../internal/telemetry/policy.go) defines the behavior for later collector work. Existing host metrics, opt-in Docker monitoring and configured private service checks keep their own contracts. The existing agent endpoint rejects unknown report fields, including nested fields, without reflecting their names or values.

| Proposed source | Only accepted observation | Maximum observation lifetime | Reader |
| --- | --- | --- | --- |
| Host posture | configurationChanged, boolean | 7 days | consenting workspace owner |
| Container posture | isolationChanged, boolean | 7 days | consenting workspace owner |
| Identity posture | permissionChanged, boolean | 24 hours | consenting workspace owner |

Keep one policy state per workspace, asset and source. Bind the caller and owner role on the server. Never accept a role or target workspace from an observation. An enrolled host alone grants no consent. Approving one source cannot enable another. Keep these observations out of public pages, MCP, logs and support exports.

Before connecting any source, show fields, reader, retention and disable controls. Record scoped actor, timestamp, source and decision with no raw payload. Accept only the single boolean for that source. Summaries expose only the approved value to the owner. Treat expired or missing data as unknown. On opt-out, disconnect or deletion, stop acceptance and purge observations, queues and derived summaries. Require fresh consent to restart. Preserve a private, metadata-only audit under the applicable review policy.

Run `go test ./internal/telemetry ./internal/agents` and the [database rehearsal](release-safeguards.md). The policy tests exercise in-memory expiry, opt-out, disconnected sources, deletion and redacted decision events. They do not establish durable deletion. Before activating a collector, implement and test authenticated consent, storage isolation, automatic expiry, deletion across replicas and backups, and persistent audit delivery.
