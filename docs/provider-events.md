# Deployment evidence

Provider events are optional. A deployment operator must verify workspace ownership and the upstream account and project before adding a binding. Use the API origin, HTTPS and separate provider secrets. Without bindings both endpoints return 404. Never commit the binding or put credentials in URLs.

Set DOWNBAD_DEPLOYMENT_BINDINGS in the backend runtime secret store to a JSON array. Each object has five string fields.

| Provider | Account | Project | Workspace | Secret |
| --- | --- | --- | --- | --- |
| github | GitHub App installation ID | Numeric repository ID | Authorized workspace slug | GitHub App webhook secret |
| vercel | Team ID | Project ID | Authorized workspace slug | Vercel webhook secret |

Use the field names in the header exactly. Require one binding per provider/account/project and a strong random secret of at least 16 characters. Rotate the secret when transferring a binding. Never accept a workspace from the sender.

- Subscribe to [GitHub deployment_status](https://docs.github.com/en/webhooks/webhook-events-and-payloads#deployment_status) at `/hooks/deployments/github`. HMAC-SHA256 authenticates the untouched body. Only successful statuses with an installation and repository ID qualify.
- Subscribe to [Vercel deployment.succeeded](https://vercel.com/docs/webhooks/webhooks-api) at `/hooks/deployments/vercel`. Verify x-vercel-signature with the provider HMAC-SHA1 protocol. A Git commit SHA in deployment metadata is required. Null target means preview.

Replay a test deployment and inspect `downbad deployments list`. IDs combine provider, project and deployment ID. Successful retries return 204 without duplication. Original timestamps determine order and the newest 500 records survive. Invalid signatures and ambiguous bindings return 403. Missing required metadata returns 400. Remove bindings and redeploy to stop ingestion. Manual records remain available.
