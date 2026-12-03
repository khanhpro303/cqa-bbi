#!/bin/bash
set -euo pipefail

case "${CATALOG_IMAGE_ENCODER_URL:-}" in
  "") exec /app/cqa-server "$@" ;;
  http://127.0.0.1:8765/embed) ;;
  *)
    echo "CATALOG_IMAGE_ENCODER_URL must be http://127.0.0.1:8765/embed inside cqa-app" >&2
    exit 64
    ;;
esac

setpriv --reuid=node --regid=node --init-groups env -i \
  CATALOG_IMAGE_MODEL_DIR=/opt/catalog-image-model HF_HUB_OFFLINE=1 HF_HUB_DISABLE_TELEMETRY=1 \
  /opt/catalog-encoder/bin/python -u /app/catalog_image_encoder.py --serve &
encoder_pid=$!
/app/cqa-server "$@" &
app_pid=$!

stop_children() {
  kill -TERM "$app_pid" "$encoder_pid" 2>/dev/null || true
  wait "$app_pid" || true
  wait "$encoder_pid" || true
}
trap 'stop_children; exit 143' TERM INT

status=0
wait -n -p stopped_pid "$app_pid" "$encoder_pid" || status=$?
if [[ "${stopped_pid:-}" == "$encoder_pid" ]]; then
  echo "Catalog image encoder exited with status $status" >&2
  if (( status == 0 )); then status=1; fi
fi
stop_children
exit "$status"
