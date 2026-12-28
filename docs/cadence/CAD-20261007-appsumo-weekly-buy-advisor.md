# Cadence Record

### `CAD-20261007-appsumo-weekly-buy-advisor` - AppSumo Weekly AI Pool Export & Asset Deduplication

| Field | Value |
|---|---|
| Status | `paused` |
| Activation Status | `migrated_to_orca` |
| Activation Mode | `orca_automation_runs_in_new` |
| Created | `2026-10-07` |
| Updated | `2026-12-28` |
| Created By | `Vec + Antigravity Agent` |
| Planned By | `Vec + Antigravity Agent` |
| Project Ref | `Objective AI Pool export from the newest complete local AppSumo snapshot; filters non-software, non-refunded owned assets, evaluated SKIP/REFUND archives, and Zone 1 blacklist; returns compact JSON plus the untouched Zone 1 human instruction; optional verdict apply writes only Notion Zone 2/3` |
| Execution Root | `{A_CODING_ROOT}/26.05.23-appsumo-cli` |
| Root Alias | `A_CODING_ROOT` |
| Runtime Project Label | `appsumo-weekly-buy-advisor` |
| Primary Runtime | `orca` |
| Runtime Systems | `Orca Wheel & Social Radar automation 76c9f550-3035-42de-8c54-563138f21c08; scripts/run_appsumo_buy_advisor.sh; scripts/appsumo_buy_advisor.py; appsumo CLI; Memory Center` |
| Runtime Locator | `Orca Wheel & Social Radar automation 76c9f550-3035-42de-8c54-563138f21c08 → runs in new → Wheel & Social Radar Chat` |
| Canonical Path | `config/sidecars/appsumo-weekly-buy-advisor/sidecar.json` |
| Schedule Frequency | `weekly` |
| Schedule Expression | `15 9 * * 1` (09:15 Asia/Shanghai weekly Monday) |
| Timezone | `Asia/Shanghai` |
| Preferred Window | `morning_review` |
| Credit Policy | `prefer_midnight_5h_cap` |
| Catch Up Policy | `catch_up_when_awake` |
| Retry Policy | `retry_3_times` |
| Retry Interval Minutes | `30` |
| Max Catch Up Age Hours | `48` |
| Execution Mode | `runs_in_new` |
| State Owner | `project_local` |
| Checkpoint Path | `.run/cadence/CAD-20261007-appsumo-weekly-buy-advisor/state.json` |
| Success Marker Pattern | `.run/cadence/CAD-20261007-appsumo-weekly-buy-advisor/YYYY-WW.success` |
| Output Owner | `Wheel & Social Radar Chat; Notion Zone 2/3 3f2e1b43-2393-815a-97e2-e06c9efcbfdc; local SQLite deals snapshot; .run/cadence/CAD-20261007-appsumo-weekly-buy-advisor/receipts/YYYY-MM-DD.md` |
| Configuration Owner | `this card; scripts/appsumo_buy_advisor.py` |
| Receipt Pattern | `.run/cadence/CAD-20261007-appsumo-weekly-buy-advisor/receipts/YYYY-MM-DD.md` |
| Evidence / Dedupe Rule | `Default AI Pool uses only objective facts from the newest complete SQLite snapshot plus Zone 1 blacklist and SKIP/REFUND archive decisions; low-review new deals remain eligible and Rules 2–7 keyword/comment/rating/competitor gates are excluded. Optional --apply-ai-verdict writes Zone 2/3 while preserving Zone 1` |
| Activation Gate | `tested 2026-12-28: live snapshot 544/544 complete, 463 candidates after four factual filters, Slack disabled; 73 tests pass; exit 0. Cadence validator still rejects the requested Orca vocabulary values and remains an explicit boundary` |
| Failure Receipt Owner | `.run/cadence/CAD-20261007-appsumo-weekly-buy-advisor/receipts/YYYY-MM-DD.md` |
| Resume Policy | `incremental skip via weekly success marker; if forced, re-scan and merge` |
| Prior Track | `CAD-20260910-appsumo-deal-monitor` |
| Stop Condition | `weekly deal scan and asset deduplication finishes, decisions recorded in durable receipts, Notion cloud doc co-maintained, and weekly success marker touched` |
| Stale After Hours | `168` |
| Max Runtime Minutes | `10` |
| Side Effect Level | `writes_local` |
| Requires Human Review | `false` |
| Network Required | `true` |
| Manual Paste Required | `false` |
| Manual Paste Payload | `not_required_sidecar_active` |
| Source Refs | `skills/appsumo-ai-advisor/SKILL.md; memory/appsumo-ai-ledger.json; scripts/appsumo_buy_advisor.py; Orca automation 76c9f550-3035-42de-8c54-563138f21c08` |
| Review Judgment | `Paused legacy Paseo/Antigravity cadence after migration to Orca Wheel & Social Radar. New automation 76c9f550-3035-42de-8c54-563138f21c08 runs in new every Monday 09:15 Asia/Shanghai and posts to Wheel & Social Radar Chat.` |
| Migration Note | `Old Paseo af05c75 paused; claim lease retired.` |

#### Prompt

```text
AppSumo 每周资产对账与采购顾问 / AppSumo Weekly Buy Advisor & Asset Deduplication
Legacy Antigravity label: appsumo-weekly-buy-advisor (paused; migrated to Orca)
Working directory: .
Cadence card: CAD-20261007-appsumo-weekly-buy-advisor

Language requirement: All conversation replies, findings, and summary messages to the user must be in Chinese (全程使用中文回复与输出汇报).

Before doing work:
# working directory is repository root

执行 AppSumo 每周资产对账与采购决策体系：

1. 输入快照与运行模式核验：
   - 默认读取 `~/Library/Application Support/appsumo-cli/appsumo.db` 的最新完整快照并执行 AI Pool 导出。
   - 只有显式 `--legacy-slack` 才检查旧流水线的周标记与静默跳过逻辑。

2. 读取云端协同文档与人类指令 (Cloud Co-maintenance Intake)：
   - 从 Notion 协同中枢（https://app.notion.com/p/cadence-AppSumo-3f2e1b432393815a97e2e06c9efcbfdc）读取【人工采购意向与协同反馈区】。
   - Zone 1 原样保留并返回人类指令摘要。默认只将【黑名单禁令 (Blacklist)】作为过滤事实，Wishlist、Newly Acquired 与 Feedback 只读，不做加权或旧竞品门禁。

3. 执行核心对账与采购决策流水线：
   - 运行默认 AI Pool 客观导出（默认不发 Slack）：
     bash scripts/run_appsumo_buy_advisor.sh
   - 默认 AI Pool 只执行四类客观事实过滤：非软件分类、未退款买家资产、2nd Brain `appsumo_purchases.md` 中的 SKIP/REFUND 评估、Zone 1 黑名单。低评论新品保留，不运行 Rules 2–7 关键词、评论数、评分或竞品门禁。
   - 旧资产底册比对、轮子去重、质量门禁、Wishlist 加权及“无空白则 0 推荐”属于显式 `--legacy-slack` 路径，不是默认导出契约。

4. 可选的人机协同非破坏性更新与留痕 (Bi-directional Sync & Archive)：
   - 默认导出不写 Notion、不发 Slack，只输出紧凑 JSON 与 Zone 1 人类指令。
   - 传入 `--apply-ai-verdict <json_path>` 时，严格保护 Zone 1，将历史归档与当期结论写入 Notion Zone 3/2。
   - 旧周标记、state.json、receipt 与 Slack 通知只属于显式 `--legacy-slack` 路径。

5. 极简中文汇报与消息主动触达：
   - 默认输出紧凑客观 JSON，不因评论数低而过滤新品，也不生成购买建议或 Slack 消息。
   - 旧通知路径与旧自然语言推荐格式仅在 `--legacy-slack` 下可用。

闭环自愈与演进要求：
- CI/CD 巡检：运行 `gh run list --limit 3` 检查远程 GitHub Actions 构建状态；若最新 run 失败，执行 `gh run view --log-failed` 定位原因并就地修复推送，确保远端流水线持续绿灯。
- 重试成功脆弱点复盘与默认固化演进：凡遇执行失败后经重试成功（Retry & Succeed）或就地自愈修复的情况，严禁仅做临时修补！必须自动启动“核心脆弱点复盘”：深入剖析为何首次会发生事故（如超时预算过紧、并发锁竞争、网络抖动无退避、凭据衰减、未做前置探活等），并在执行凭据（reports/runs/）与运行日志中输出明确的【核心脆弱点复盘】与【建议加固方案】；更必须默认执行固化演进（Evolve by Default），就地加固底层脚本（增加超时缓冲/指数退避/锁隔离）或更新 Cadence Card 契约，杜绝同类隐形事故在无人值守时再次发生。
- 视觉巡检与真实端到端演练（ego-browser）：涉及 BuildFast 博客页面生成、SEO 文章发布或前端/结算交互流程时，必须在页面生成/构建或发布后通过 `ego-browser` 进行真实视觉巡检，并在 `reports/screenshots/` 落盘带日期的真实全屏截图与渲染凭据，持续测试调优直至界面排版、封面图片与转化 CTA 完全正常（E2E tested till good）；已获用户永久全权预授权自主完成登录、OAuth 授权与免密放行，严禁擅自挂起；操作强制采用智能体编程式方案优先（Agentic Programmatic Way：API/CLI/脚本优先，浏览器内采用 Tier-1 page.evaluate() 原子化 DOM 批处理，消灭逐点低效鼠标模拟以保障极致速度与确定性高精度）。
- 真实对账与两端验证：写完从真实环境对答案，必须生成真实落地凭据。
- 极简汇报与人类注意力保护：默认极简汇报或优雅跳过（Protect Human Attention）。
- 自治目标与抗抖闭环：以 `/goal` 模式闭环执行。
- 系统演进与防腐化写回：将能力收敛至原生工具链（Extend than fork）；更新 CHANGELOG 并同步写回底册（SSOT）。
```
