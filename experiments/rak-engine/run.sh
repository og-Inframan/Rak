#!/bin/sh
# Boot PocketBase on an app.yaml with the engine: ./run.sh APP.yaml PORT
set -e
cd "$(dirname "$0")"
PB=${PB:-pocketbase}
DATA=${DATA:-./pb_data}
python3 compile.py "$1" pb_hooks/spec.json
rm -rf "$DATA"
$PB superuser upsert admin@test.in 'Passw0rd!x9' --dir "$DATA" >/dev/null
exec env ADMIN_STAFF="${ADMIN_STAFF:-owner@test.in}" $PB serve --dir "$DATA" --hooksDir pb_hooks --http "127.0.0.1:${2:-8091}"
