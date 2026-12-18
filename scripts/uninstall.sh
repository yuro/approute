#!/bin/zsh
set -euo pipefail

SCRIPT="${0:A}"

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  cat <<'EOF'
用法: ./scripts/uninstall.sh [--remove-app] [--purge]

  --remove-app   同时删除 /Applications/AppRoute.app
  --purge        同时删除配置、控制令牌和日志

卸载会先停止分流并删除 AppRoute 添加的 0/1、128/1 路由与
带 "# AppRoute managed" 标记的 /etc/resolver 文件。
EOF
  exit 0
fi

if [[ "$EUID" -ne 0 ]]; then
  exec sudo "$SCRIPT" "$@"
fi

if [[ -x /usr/local/bin/approute ]]; then
  exec /usr/local/bin/approute uninstall "$@"
fi

echo "未找到 /usr/local/bin/approute；如果 daemon 仍在运行，请先检查 LaunchDaemon com.approute.daemon。" >&2
exit 1
