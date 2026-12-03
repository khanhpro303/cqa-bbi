#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

operation=${1:?}
tenant_slug=${2:?}
expected_parent=${3-}
revision=${4:?}
[[ "$tenant_slug" =~ ^[a-z0-9_-]{1,64}$ && "$revision" =~ ^[a-f0-9]{40}$ ]]
case "$operation" in inspect|sync|prune|verify|enable|disable) ;; *) exit 1 ;; esac

backup_root=/home/karien/cqa-backups
exec 9>"$backup_root/.deploy.lock"
flock -n 9

compose=(docker compose -p cqa-personal-zalo -f docker-compose.yml)
for override in docker-compose.browser-run.yml docker-compose.override.yml; do
  if [[ -f "$override" ]]; then
    compose+=(-f "$override")
  fi
done

healthy_revision() {
  python3 -c 'import json, sys; data=json.load(sys.stdin); sys.exit(not (data.get("status")=="ok" and data.get("version")==sys.argv[1]))' "$revision"
}

app_health() {
  docker exec cqa-app wget -q -T 5 -O - http://127.0.0.1:8080/health | healthy_revision
}

encoder_url=http://127.0.0.1:8765/embed
collection=catalog_images_v1
app_health

catalog() {
  docker exec -i -e "ASTRA_DB_CATALOG_IMAGE_COLLECTION=$collection" cqa-app \
    /app/catalog-image-sync --tenant-slug "$tenant_slug" "$@"
}

encoder_health() {
  docker exec cqa-app wget --no-proxy -q -T 3 -O /dev/null http://127.0.0.1:8765/health
}

gateway_health() {
  docker exec cqa-personal-zalo-gateway node --input-type=module -e '
    const response = await fetch("http://127.0.0.1:3100/ready", { signal: AbortSignal.timeout(5000) });
    const { ready, pool, sync } = await response.json();
    if (!pool || !sync || response.status !== (ready ? 200 : 503) ||
        !sync.running || pool.connectingAccounts > 0 ||
        pool.connectedAccounts + pool.disconnectedAccounts + pool.qrPendingAccounts !== pool.totalAccounts) {
      process.exit(1);
    }
    console.log(JSON.stringify([ready, pool.connectedAccounts, pool.totalAccounts]));
  '
}

wait_for_services() {
  local encoder_expected=$1 gateway
  for wait_attempt in $(seq 1 36); do
    if app_health && gateway=$(gateway_health) &&
      python3 -c '
import json, sys
before, after = map(json.loads, sys.argv[1:])
sys.exit(not ((not before[0] or after[0]) and after[1] >= before[1] and after[2] == before[2]))
' "$previous_gateway" "$gateway" &&
      { { [[ "$encoder_expected" == 1 ]] && encoder_health; } ||
        { [[ "$encoder_expected" == 0 ]] && ! encoder_health; }; }; then
      return 0
    fi
    sleep 5
  done
  return 1
}

reload_proxy() {
  docker exec cqa-nginx nginx -t &&
    docker exec cqa-nginx nginx -s reload &&
    curl -fsS --max-time 10 https://crm.bbi.vn/health | healthy_revision
}

case "$operation" in
  inspect)
    df -h . /var/lib/docker
    awk '/^MemAvailable:/ {printf "Host RAM available: %.0f MiB\n", $2/1024}' /proc/meminfo
    catalog </dev/null
    exit
    ;;
  sync|prune)
    sync_args=(--apply --timeout 100m)
    if [[ "$operation" == prune ]]; then sync_args+=(--prune); fi
    if encoder_health; then
      catalog "${sync_args[@]}" </dev/null
    else
      awk '/^MemTotal:/ {t=$2} /^MemAvailable:/ {a=$2} END {exit (a < t/4 + 1572864)}' /proc/meminfo ||
        { echo "Insufficient free RAM for the isolated encoder." >&2; exit 1; }
      # Use the same built image in an isolated process while lookup is disabled.
      "${compose[@]}" run --rm --no-deps -T --entrypoint /bin/bash \
        -e "ASTRA_DB_CATALOG_IMAGE_COLLECTION=$collection" \
        -e "CATALOG_IMAGE_ENCODER_URL=$encoder_url" app -ec '
        setpriv --reuid=node --regid=node --init-groups env -i \
          CATALOG_IMAGE_MODEL_DIR=/opt/catalog-image-model HF_HUB_OFFLINE=1 HF_HUB_DISABLE_TELEMETRY=1 \
          /opt/catalog-encoder/bin/python -u /app/catalog_image_encoder.py --serve &
        encoder_pid=$!
        trap "kill $encoder_pid 2>/dev/null || true; wait $encoder_pid 2>/dev/null || true" EXIT
        for wait_attempt in $(seq 1 30); do
          if wget --no-proxy -q -T 2 -O /dev/null http://127.0.0.1:8765/health; then
            /app/catalog-image-sync --tenant-slug "$@"
            exit
          fi
          kill -0 "$encoder_pid"
          sleep 2
        done
        echo "Index encoder did not become ready." >&2
        exit 1
      ' bash "$tenant_slug" "${sync_args[@]}"
    fi
    exit
    ;;
  verify|enable)
    [[ "$expected_parent" =~ ^[A-Za-z0-9_-]{1,100}$ ]]
    report=$(catalog --verify </dev/null)
    printf '%s\n' "$report"
    if [[ "$operation" == enable ]]; then
      python3 -c '
import json, sys
r = json.loads(sys.argv[1])
if r["sources"] <= 0 or r["remaining"] * 20 > r["sources"] or r["stale"] or r["failed"]:
    sys.exit("Catalog lookup needs at least 95% coverage and zero stale documents.")
print("Catalog coverage: {}/{}.".format(r["sources"] - r["remaining"], r["sources"]))
' "$report"
    fi
    candidates=$(base64 -d | catalog --query-vector-stdin)
    python3 -c '
import json, sys
expected, matches = sys.argv[1], json.loads(sys.argv[2])
if not matches or any(item["ParentCode"] != expected or not item["SKU"] for item in matches):
    sys.exit("The image did not identify the expected catalog line.")
print(f"Image recognized as {expected}; {len(matches)} matching catalog colorways.")
' "$expected_parent" "$candidates"
    if [[ "$operation" == verify ]]; then exit; fi
    ;;
  disable)
    report=$(catalog </dev/null)
    ;;
esac

# Keep settings scoped to one tenant. Only the three catalog keys are changed.
tenant_id=$(python3 -c 'import json, sys; print(json.loads(sys.argv[1])["tenant_id"])' "$report")
[[ "$tenant_id" =~ ^[A-Za-z0-9_-]{1,36}$ ]]
previous_gateway=$(gateway_health)
previous_encoder=0
if encoder_health; then previous_encoder=1; fi
env_path=$(python3 -c 'from pathlib import Path; print(Path(".env").resolve(strict=True))')
env_backup=$(mktemp "$backup_root/.catalog-image-env.XXXXXXXX")
cp -p -- "$env_path" "$env_backup"
settings_changed=0
on_exit() {
  local result=$?
  if (( result != 0 && settings_changed )) && ! cmp -s -- "$env_path" "$env_backup"; then
    if ! cp -p -- "$env_backup" "$env_path" ||
      ! "${compose[@]}" up -d --no-build --pull never --no-deps app personal-zalo-gateway ||
      ! wait_for_services "$previous_encoder" || ! reload_proxy; then
      echo "Could not verify configuration rollback. Backup retained at $env_backup." >&2
      return
    fi
    echo "Previous catalog configuration and service health restored." >&2
  fi
  rm -f -- "$env_backup"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' HUP TERM

settings_changed=1
python3 - "$env_path" "$operation" "$tenant_id" "$encoder_url" "$collection" <<'PYTHON'
import os, re, stat, sys, tempfile
from pathlib import Path

path, operation, tenant, url, collection = sys.argv[1:]
path = Path(path)
content = path.read_bytes()
keys = {
    b"CATALOG_IMAGE_TENANT_ID": tenant.encode(),
    b"CATALOG_IMAGE_ENCODER_URL": url.encode(),
    b"ASTRA_DB_CATALOG_IMAGE_COLLECTION": collection.encode(),
}
pattern = re.compile(rb"(?m)^[ \t]*(?:export[ \t]+)?(" + b"|".join(keys) + rb")[ \t]*=[ \t]*([^\r\n]*)(?:\r?\n|$)")
for key, value in pattern.findall(content):
    configured = value.partition(b"#")[0].strip().strip(b"'\x22")
    if key == b"CATALOG_IMAGE_TENANT_ID" and configured and configured != keys[key]:
        sys.exit("Catalog lookup is already assigned to a different tenant.")

updated = pattern.sub(b"", content)
if operation == "enable":
    updated = updated.rstrip(b"\r\n") + b"\n"
    updated += b"".join(key + b"=" + value + b"\n" for key, value in keys.items())
if updated == content:
    sys.exit(0)
fd, temporary = tempfile.mkstemp(dir=path.parent, prefix=".env.catalog-image.")
try:
    with os.fdopen(fd, "wb") as output:
        os.fchmod(output.fileno(), stat.S_IMODE(path.stat().st_mode))
        output.write(updated)
        output.flush()
        os.fsync(output.fileno())
    os.replace(temporary, path)
finally:
    Path(temporary).unlink(missing_ok=True)
PYTHON

if cmp -s -- "$env_path" "$env_backup"; then
  settings_changed=0
  echo "Catalog configuration already matches the requested state."
  exit
fi
"${compose[@]}" config --quiet
"${compose[@]}" up -d --no-build --pull never --no-deps app personal-zalo-gateway

encoder_expected=0
if [[ "$operation" == enable ]]; then encoder_expected=1; fi
wait_for_services "$encoder_expected"
if ! curl -fsS --max-time 10 https://crm.bbi.vn/health | healthy_revision; then
  reload_proxy
fi
settings_changed=0
echo "Catalog image lookup operation $operation verified for the configured tenant."
