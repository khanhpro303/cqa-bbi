#!/usr/bin/env bash
# Runs on the production host. Moves the CQA app from a remote Redis to the one
# in docker-compose.redis.yml.
#
#   redis_on_vps.sh prepare   start Redis and rehearse the copy; the app keeps
#                             running on its current Redis
#   redis_on_vps.sh switch    stop the app, copy, start it on the new Redis;
#                             goes back to the old Redis if the app is unhealthy
#
# Arguments after the command go to /app/redis-copy, e.g. --exclude 'rq:*' for
# keys of another project that shares the old Redis. The old Redis is only read.
set -Eeuo pipefail
umask 077

action=${1:-}
[[ "$action" == prepare || "$action" == switch ]] || {
  sed -n '2,13s/^# \{0,1\}//p' "$0"
  exit 64
}
shift
# Heartbeats of the running workers would look like live workers on the copy.
copy_args=(--exclude 'asynq:servers*' --exclude 'asynq:workers*' "$@")

cd "${CQA_ROOT:-/home/karien/cqa-personal-zalo}"
backup_root=${CQA_BACKUP_ROOT:-/home/karien/cqa-backups}
redis_env=${CQA_REDIS_ENV:-/home/karien/.cqa-redis.env}

# Same project and files as scripts/deploy_vps_images.sh.
app_compose=(docker compose -p cqa-personal-zalo -f docker-compose.yml)
for file in docker-compose.browser-run.yml docker-compose.override.yml; do
  if [[ -f "$file" ]]; then app_compose+=(-f "$file"); fi
done
redis_compose=(docker compose --env-file "$redis_env" -f docker-compose.redis.yml)

exec 9>"$backup_root/.deploy.lock"
flock -n 9 || { echo "A deploy is running. Try again when it ends." >&2; exit 1; }

app_health() {
  docker exec cqa-app wget -q -T 5 -O /dev/null http://127.0.0.1:8080/health 2>/dev/null
}

wait_for_app() {
  local attempt
  for ((attempt = 1; attempt <= ${CQA_HEALTH_ATTEMPTS:-36}; attempt++)); do
    if app_health; then return 0; fi
    sleep "${CQA_HEALTH_INTERVAL:-5}"
  done
  return 1
}

new_redis() {
  docker exec cqa-redis sh -c 'REDISCLI_AUTH="$REDIS_PASSWORD" exec redis-cli "$@"' redis-cli "$@"
}

# The app image holds the copy tool, and the app service holds the current
# REDIS_URL. The new URL is passed by name so it stays out of `ps`.
copy_keys() {
  TARGET_REDIS_URL="$new_url" "${app_compose[@]}" run --rm --no-deps -T --pull never \
    -e TARGET_REDIS_URL --entrypoint /app/redis-copy app "${copy_args[@]}" "$@"
}

# Replaces the one REDIS_URL line of .env with the URL read from stdin and
# prints the old one. Everything else, the mode and the owner stay the same.
swap_redis_url() {
  python3 -c '
import os, re, sys, tempfile
from pathlib import Path

path = Path(".env").resolve(strict=True)
url = sys.stdin.buffer.read().strip()
env = path.read_bytes()
found = list(re.finditer(rb"(?m)^[ \t]*(?:export[ \t]+)?REDIS_URL[ \t]*=[ \t]*([^\r\n]*)", env))
if len(found) != 1 or not url:
    sys.exit(".env must have exactly one REDIS_URL line")
start, end = found[0].span()
fd, tmp = tempfile.mkstemp(prefix=".env.redis.", dir=path.parent)
try:
    with os.fdopen(fd, "wb") as stream:
        stream.write(env[:start] + b"REDIS_URL=" + url + env[end:])
        stream.flush()
        os.fsync(stream.fileno())
    info = path.stat()
    os.chmod(tmp, info.st_mode & 0o7777)
    if (info.st_uid, info.st_gid) != (os.geteuid(), os.getegid()):
        os.chown(tmp, info.st_uid, info.st_gid)
    os.replace(tmp, path)
except BaseException:
    os.unlink(tmp)
    raise
sys.stdout.buffer.write(found[0].group(1).strip() + b"\n")
'
}

if [[ "$action" == prepare && ! -e "$redis_env" ]]; then
  # Hex only: the value goes into a URL and through Compose interpolation.
  printf 'REDIS_PASSWORD=%s\n' "$(python3 -c 'import secrets; print(secrets.token_hex(32))')" > "$redis_env"
fi
password=$(sed -n 's/^REDIS_PASSWORD=//p' "$redis_env")
[[ "$password" =~ ^[0-9a-f]{64}$ ]] || { echo "$redis_env has no valid REDIS_PASSWORD." >&2; exit 1; }
new_url="redis://:$password@cqa-redis:6379/0"

app_health || { echo "The app is not healthy, so nothing was changed." >&2; exit 1; }
if [[ "$(docker exec cqa-app printenv REDIS_URL)" == "$new_url" ]]; then
  echo "The app already uses cqa-redis."
  exit 0
fi

if [[ "$action" == prepare ]]; then
  "${redis_compose[@]}" up -d --wait
  new_redis flushall >/dev/null
  copy_keys -apply
  # The rehearsal copy is stale as soon as the app handles another message.
  new_redis flushall >/dev/null
  echo "Ready. The app still uses its old Redis. Next: $0 switch${*:+ ${*@Q}}"
  exit 0
fi

test "$(docker inspect -f '{{.State.Health.Status}}' cqa-redis)" = healthy
old_url=""
app_stopped=0
on_exit() {
  local result=$?
  trap - EXIT
  if (( result != 0 && app_stopped )); then
    echo "Switch failed. Starting the app on its old Redis." >&2
    if [[ -n "$old_url" ]]; then printf '%s' "$old_url" | swap_redis_url >/dev/null; fi
    "${app_compose[@]}" up -d --no-build --pull never --no-deps app || true
    if wait_for_app; then
      echo "The app is healthy on its old Redis." >&2
    else
      echo "THE APP IS DOWN. Check: docker logs cqa-app" >&2
    fi
  fi
  exit "$result"
}
trap on_exit EXIT

new_redis flushall >/dev/null
started=$SECONDS
app_stopped=1
"${app_compose[@]}" stop app
copy_keys -apply
old_url=$(printf '%s' "$new_url" | swap_redis_url)
"${app_compose[@]}" up -d --no-build --pull never --no-deps app
wait_for_app
# A Compose file could still set REDIS_URL, and a crash loop can look healthy
# for a moment. The workers register themselves in Redis when they start.
test "$(docker exec cqa-app printenv REDIS_URL)" = "$new_url"
test "$(docker inspect -f '{{.RestartCount}}' cqa-app)" = 0
for attempt in $(seq 1 15); do
  workers=$(new_redis zcard asynq:servers)
  if (( workers > 0 )); then break; fi
  sleep 2
done
(( workers > 0 ))
app_stopped=0
echo "The app runs on cqa-redis with $workers worker groups. It was down for about $((SECONDS - started)) seconds."
