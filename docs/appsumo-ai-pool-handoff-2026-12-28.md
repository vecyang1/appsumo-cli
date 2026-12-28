# AppSumo AI Pool Handoff — 2026-12-28

## Readiness and outcome

Outcome is a safe AI-pool handoff for AppSumo buying decisions. The export reads one newest complete local SQLite catalog snapshot, applies only objective exclusions, prints Zone 1 human instructions, and never sends Slack. An optional verdict apply writes only Notion Zone 2/3 through the existing co-maintenance owner.

Closure proof is the new unit-test coverage, full repository tests and static/security checks, cadence-card validation, and a merged PR. Non-goals are purchase/refund/account mutation, Slack delivery, and changing Zone 1 human text.

## Wave-0 architecture lock

- Performance and edge: SQLite-only export from the newest snapshot is bounded and deterministic. No browser or network call is required for catalog facts.
- Auth/secrets: Notion token remains environment/owner-file sourced. No credentials enter JSON, tests, logs, or docs. The export has no Slack token path.
- Design/copy: output is compact machine JSON with an explicit `zone1_human_instruction` and customer/operator-facing Chinese wording. Existing Notion Zone 1 remains the source of human intent.
- Cloud/CI/observability: `--apply-ai-verdict` reuses `sync_co_maintained_notion_doc` as the Zone 2/3 write owner. Shell default is silent export. Legacy Slack is opt-in.
- SEO/assets: backend-only change, no public pages or visual assets.

## Wheel check and topology

Existing advisor, SQLite schema, Notion co-maintenance function, and shell cadence entry are adopted. No new dependency, datastore, scheduler, or browser path is introduced. Graphify and GitNexus were refreshed in the isolated worktree before edits. The current main checkout remains untouched.

## Critical path

1. Add pure snapshot/export helpers and CLI flags.
2. Add optional verdict apply with Zone 1 protection.
3. Make shell default export and explicit legacy Slack opt-in.
4. Add adversarial tests, run full checks, update cadence registry, open and merge PR.

## Deferred or explicitly unverified

Live Notion mutation, Slack posting, and real AppSumo purchase data are not performed by this handoff. A live export can only be claimed complete when the local DB snapshot and Zone 1 read are available. Browser work is unnecessary.

## Handoff

Implementation branch: `codex/appsumo-ai-pool-handoff` in `/private/tmp/appsumo-handoff.jxzfaG`. Main checkout and prior scheduler state are read-only. Final handoff records PR URL, merge hash, test exit codes, cadence validation, and any remaining boundary.
