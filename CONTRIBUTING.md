# Contributing to down bad API

Create a short-lived branch from `master`. Use a fork if you lack write access. For larger changes, discuss the user problem in an issue first. Report vulnerabilities [privately](SECURITY.md).

Use Go 1.27.5. Run the [verification suite](docs/go-migration.md#verification) in this module. Format Go with gofmt. Test workspace isolation and avoid logging tokens. Use disposable databases. Add new migrations under `supabase/migrations` starting at `011_short_name.sql` without transaction wrappers. Preserve earlier files and ensure a previous API release can still run after migration.

Open a PR into `master`. Include a regression test, verification steps and rollout notes. For changes to shared API contracts, link the companion PR and keep the existing client working until the new one is deployed. Update the root [README.md](README.md), [HANDOFF.md](HANDOFF.md), and [CHANGELOG.md](CHANGELOG.md) for every change set before committing or pushing. Contributions use the [MIT license](LICENSE).
