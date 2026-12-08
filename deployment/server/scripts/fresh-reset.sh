#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"

cat >&2 <<'EOF'
DANGER: this deletes the local deployment PostgreSQL, NATS and Caddy volumes.
This is intended ONLY for disposable lab environments.

Type exactly:
    DELETE-LAB-DATA
EOF

read -r answer
[[ "$answer" == "DELETE-LAB-DATA" ]] || {
  echo "Cancelled."
  exit 1
}

docker compose \
  --env-file "$SERVER_DIR/.env" \
  -f "$SERVER_DIR/compose.yaml" \
  down -v

echo "Lab volumes deleted."
