#!/usr/bin/env bash
set -euo pipefail
# Database dumps are private, and an existing backup must never be overwritten.
umask 077
set -o noclobber

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
BACKUP_DIR="$SERVER_DIR/backups"

mkdir -p "$BACKUP_DIR"

set -a
# shellcheck source=/dev/null
source "$SERVER_DIR/.env"
set +a

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
out="$BACKUP_DIR/push_service_${stamp}.dump"

docker compose \
  --env-file "$SERVER_DIR/.env" \
  -f "$SERVER_DIR/compose.yaml" \
  exec -T postgres \
  pg_dump \
    -U "${POSTGRES_USER:-push_service}" \
    -d "${POSTGRES_DB:-push_service}" \
    -Fc > "$out"

echo "Backup written: $out"
