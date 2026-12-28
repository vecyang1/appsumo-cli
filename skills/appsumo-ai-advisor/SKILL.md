---
name: appsumo-ai-advisor
description: Objective AppSumo AI-pool handoff and optional Notion Zone 2/3 verdict apply.
---

# AppSumo AI Advisor

Use the local AppSumo SQLite snapshot as the factual source. Run from the repository root.

```sh
python3 scripts/appsumo_buy_advisor.py --export-ai-pool --json
```

The export locks the newest complete `~/Library/Application Support/appsumo-cli/appsumo.db` snapshot and excludes only non-software classifications, non-refunded buyer products, explicit `SKIP`/`REFUND` archive entries, and Notion Zone 1 blacklist matches. It does not apply review-count, rating, keyword, or overlap recommendation gates and never sends Slack.

An AI-produced verdict may be applied only through:

```sh
python3 scripts/appsumo_buy_advisor.py --apply-ai-verdict <json_path> --json
```

The existing Notion co-maintenance owner preserves Zone 1 and writes the verdict to Zone 2 with historical material in Zone 3. Never put credentials or raw buyer exports in this skill or its ledger.
