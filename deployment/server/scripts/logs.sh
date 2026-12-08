#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"

docker compose \
  --env-file "$SERVER_DIR/.env" \
  -f "$SERVER_DIR/compose.yaml" \
  logs -f --tail=200 "${@:-}"
