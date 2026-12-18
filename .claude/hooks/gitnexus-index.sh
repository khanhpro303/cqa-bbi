#!/bin/bash
# SessionStart (chạy nền): tạo / cập nhật index GitNexus cho repo trên cloud.
# MCP server tự nhận index khi index xong, nên không cần chặn lúc khởi động.
# Chạy lại an toàn: bỏ qua nếu index đã khớp HEAD và đã có tìm kiếm full-text.
set -uo pipefail

[ "${CLAUDE_CODE_REMOTE:-}" = "true" ] || exit 0

echo '{"async": true, "asyncTimeout": 900000}'

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=gitnexus.conf
. "$here/gitnexus.conf"

root="${CLAUDE_PROJECT_DIR:-$(cd "$here/../.." && pwd)}"
cd "$root" || exit 0
# Claude Code chạy các hook SessionStart song song: chờ hook cài CLI xong (tối đa 5 phút).
for _ in $(seq 1 300); do
  command -v gitnexus >/dev/null && break
  sleep 1
done
command -v gitnexus >/dev/null || { echo "GitNexus: chưa cài CLI, bỏ qua index." >&2; exit 0; }

# Log và khóa để trong .claude/ (đã gitignore). Không để trong .gitnexus/:
# GitNexus từ chối ghi vào thư mục index có file lạ.
log=.claude/gitnexus-index.log
exec 9>.claude/gitnexus-index.lock
# Một phiên index một lúc (startup/resume/compact có thể gọi chồng nhau).
flock -n 9 || exit 0

# Cho phép tải extension full-text (FTS) của LadybugDB nếu mạng cho phép.
export GITNEXUS_LBUG_EXTENSION_INSTALL="${GITNEXUS_LBUG_EXTENSION_INSTALL:-auto}"

# Trạng thái index hiện tại: commit đã index, FTS, và repo đã có trong registry chưa.
read -r indexed_commit fts_status registered < <(GN_NAME="$GITNEXUS_REPO_NAME" node -e '
  const fs = require("fs"), os = require("os"), path = require("path");
  const read = (f) => { try { return JSON.parse(fs.readFileSync(f, "utf8")); } catch { return null; } };
  const m = read(".gitnexus/meta.json") || {};
  const home = process.env.GITNEXUS_HOME || path.join(os.homedir(), ".gitnexus");
  const reg = read(path.join(home, "registry.json")) || [];
  const ok = reg.some((r) => r.name === process.env.GN_NAME && path.resolve(r.path) === process.cwd());
  console.log(m.lastCommit || "none", ((m.capabilities || {}).fts || {}).status || "none", ok ? 1 : 0);
' 2>/dev/null || echo "none none 0")
head="$(git rev-parse HEAD 2>/dev/null || echo unknown)"

{
  echo "=== $(date -u +%FT%TZ) HEAD=$head index=$indexed_commit fts=$fts_status registered=$registered"
  if [ "$indexed_commit" != "$head" ] || [ "$registered" = "0" ]; then
    # --skip-agents-md: không ghi đè CLAUDE.md / AGENTS.md đã commit trong repo.
    gitnexus analyze --name "$GITNEXUS_REPO_NAME" --skip-agents-md
  elif [ "$fts_status" != "available" ]; then
    gitnexus analyze --repair-fts --name "$GITNEXUS_REPO_NAME" --skip-agents-md
  else
    echo "Index đã mới, bỏ qua."
  fi
  echo "=== xong, mã thoát $?"
} >>"$log" 2>&1

# CLAUDE.md / AGENTS.md trỏ tới .claude/skills/gitnexus/<skill>/SKILL.md, còn analyze
# cài skill thẳng vào .claude/skills/gitnexus-*/. Tạo liên kết để đường dẫn nào cũng đúng.
if compgen -G ".claude/skills/gitnexus-*" >/dev/null; then
  mkdir -p .claude/skills/gitnexus
  for d in .claude/skills/gitnexus-*/; do
    d="${d%/}"
    ln -sfn "../${d##*/}" ".claude/skills/gitnexus/${d##*/}"
  done
fi

exit 0
