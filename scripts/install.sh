#!/bin/zsh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="${0:A}"

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  cat <<'EOF'
用法: ./scripts/install.sh

默认会先构建，再通过 macOS 管理员授权安装：
  /Library/Application Support/AppRoute/approuted
  /Library/LaunchDaemons/com.approute.daemon.plist
  /usr/local/bin/approute
  /Applications/AppRoute.app

安装后不会自动接管流量；打开 AppRoute.app 或运行 approute start 才会启动。
EOF
  exit 0
fi

if [[ "${1:-}" == "--skip-build" ]]; then
  shift
fi

if [[ "$EUID" -ne 0 ]]; then
  if [[ "${APPROUTE_ALREADY_BUILT:-0}" != "1" ]]; then
    "$ROOT/scripts/build.sh"
  fi
  exec sudo env APPROUTE_ALREADY_BUILT=1 "$SCRIPT" --skip-build "$@"
fi

if [[ ! -x "$ROOT/dist/approute" || ! -x "$ROOT/dist/approuted" || ! -d "$ROOT/dist/AppRoute.app" ]]; then
  echo "未找到构建产物，请先以普通用户运行: $ROOT/scripts/build.sh" >&2
  exit 1
fi

"$ROOT/dist/approute" install \
  --app "$ROOT/dist/AppRoute.app" \
  --daemon "$ROOT/dist/approuted"
