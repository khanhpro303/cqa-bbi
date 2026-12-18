#!/bin/bash
# SessionStart (đồng bộ): cài GitNexus CLI cho phiên Claude Code trên cloud.
# Chỉ chạy trên cloud, bỏ qua nếu đã đúng phiên bản. Lỗi mạng không làm hỏng phiên.
set -uo pipefail

[ "${CLAUDE_CODE_REMOTE:-}" = "true" ] || exit 0

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=gitnexus.conf
. "$here/gitnexus.conf"

current="$(gitnexus --version 2>/dev/null || true)"
if [ "$current" = "$GITNEXUS_VERSION" ]; then
  exit 0
fi

echo "GitNexus: cài gitnexus@$GITNEXUS_VERSION (đang có: ${current:-chưa cài})" >&2
if ! npm install -g --no-fund --no-audit "gitnexus@$GITNEXUS_VERSION" >&2; then
  echo "GitNexus: cài thất bại, phiên vẫn chạy nhưng không có MCP GitNexus." >&2
fi
exit 0
