#!/bin/bash
# Khởi động MCP server GitNexus (stdio) cho Claude Code, dùng được cả trên cloud lẫn máy cá nhân.
# Ưu tiên CLI cài sẵn; trên cloud chờ hook cài xong; cuối cùng mới dùng npx.
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=gitnexus.conf
. "$here/gitnexus.conf"

if [ "${CLAUDE_CODE_REMOTE:-}" = "true" ]; then
  for _ in $(seq 1 20); do
    command -v gitnexus >/dev/null && break
    sleep 1
  done
fi

if command -v gitnexus >/dev/null; then
  exec gitnexus mcp "$@"
fi
exec npx -y "gitnexus@$GITNEXUS_VERSION" mcp "$@"
