#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"
LOG_DIR="$REPO_ROOT/logs"
mkdir -p "$LOG_DIR"

echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] Starting AppSumo Weekly Buy Advisor Cadence ==="

# The AI-pool handoff is the safe default. The previous keyword/rating pipeline
# and its Slack delivery are opt-in only via --legacy-slack.
LEGACY_SLACK=false
FORWARD_ARGS=()
for arg in "$@"; do
  if [ "$arg" = "--legacy-slack" ]; then
    LEGACY_SLACK=true
  else
    FORWARD_ARGS+=("$arg")
  fi
done

if [ "$LEGACY_SLACK" = "false" ]; then
  EXPORT_OUTPUT="$(mktemp "${TMPDIR:-/tmp}/appsumo-ai-pool.XXXXXX")"
  trap 'rm -f "$EXPORT_OUTPUT"' EXIT
  if ! python3 "$REPO_ROOT/scripts/appsumo_buy_advisor.py" --export-ai-pool --json "${FORWARD_ARGS[@]}" > "$EXPORT_OUTPUT"; then
    cat "$EXPORT_OUTPUT"
    echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] AI Pool export failed ===" >&2
    exit 1
  fi
  cat "$EXPORT_OUTPUT"
  if grep -q '"status":"ready"' "$EXPORT_OUTPUT"; then
    echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] AI Pool export completed (Slack disabled) ==="
    exit 0
  fi
  echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] AI Pool export blocked; no success claim ===" >&2
  exit 2
fi

# Auto-detect local proxy port for robust overseas network traversal and DNS fallback
if [ -z "${http_proxy:-}" ] && [ -z "${HTTP_PROXY:-}" ]; then
  for port in 7897 7890; do
    if nc -z 127.0.0.1 "$port" 2>/dev/null; then
      export http_proxy="http://127.0.0.1:$port"
      export https_proxy="http://127.0.0.1:$port"
      export all_proxy="socks5://127.0.0.1:$port"
      export HTTP_PROXY="http://127.0.0.1:$port"
      export HTTPS_PROXY="http://127.0.0.1:$port"
      export ALL_PROXY="socks5://127.0.0.1:$port"
      echo "[*] Injected local proxy configuration (port $port) for overseas APIs"
      break
    fi
  done
fi

# 1. Incremental Skip Gate: strictly use ISO 8601 week (%G-W%V).
# Never alias %Y-W%W as a fallback: in years starting Thu-Sun (e.g. 2026),
# %Y-W%W lags %G-W%V by 1 and collides with the previous week's ISO marker.
WEEK_MARKER="$REPO_ROOT/.run/cadence/CAD-20261007-appsumo-weekly-buy-advisor/$(date -u +%G-W%V).success"
FORCE=false
DRY_RUN=false
for arg in "${FORWARD_ARGS[@]}"; do
  if [ "$arg" = "--force" ]; then
    FORCE=true
  elif [ "$arg" = "--dry-run" ]; then
    DRY_RUN=true
  fi
done

if [ -f "$WEEK_MARKER" ] && [ "$FORCE" = "false" ] && [ "$DRY_RUN" = "false" ]; then
  echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] Weekly success marker present: skipping redundant network sync ==="
  python3 "$REPO_ROOT/scripts/appsumo_buy_advisor.py" "${FORWARD_ARGS[@]}" --legacy-slack
  echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] AppSumo Weekly Buy Advisor Cadence Gracefully Skipped ==="
  exit 0
fi

# 2. Sync live deals catalog to local SQLite (only when active run is needed)
"$REPO_ROOT/appsumo" deals sync || true

# 3. Run asset-aware Buy Advisor & Deduplication Engine
python3 "$REPO_ROOT/scripts/appsumo_buy_advisor.py" "${FORWARD_ARGS[@]}" --legacy-slack

echo "=== [$(date '+%Y-%m-%d %H:%M:%S')] AppSumo Weekly Buy Advisor Cadence Completed Successfully ==="
