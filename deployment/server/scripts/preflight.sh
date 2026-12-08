#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
REPO_ROOT="$(cd -- "$SERVER_DIR/../.." && pwd)"

fail() {
  printf 'ERROR: %s\n' "$*" >&2
  exit 1
}

command -v docker >/dev/null 2>&1 || fail "docker is required"
docker compose version >/dev/null 2>&1 || fail "docker compose v2 is required"

[[ -f "$REPO_ROOT/go.mod" ]] || fail "go.mod not found at repo root: $REPO_ROOT"
[[ -d "$REPO_ROOT/cmd/api" ]] || fail "cmd/api not found"
[[ -d "$REPO_ROOT/cmd/outbox" ]] || fail "cmd/outbox not found"
[[ -d "$REPO_ROOT/migrations" ]] || fail "migrations/ not found"

if [[ ! -f "$SERVER_DIR/.env" ]]; then
  fail "deployment/server/.env is missing; copy .env.example first"
fi

set -a
# shellcheck source=/dev/null
source "$SERVER_DIR/.env"
set +a

[[ -n "${DATABASE_URL:-}" ]] || fail "DATABASE_URL is empty"
[[ -n "${POSTGRES_PASSWORD:-}" ]] || fail "POSTGRES_PASSWORD is empty"

if [[ "$POSTGRES_PASSWORD" == *CHANGE_ME* ]] || [[ "$DATABASE_URL" == *CHANGE_ME* ]]; then
  fail "replace CHANGE_ME credentials before starting"
fi

if [[ "${PUSH_HEARTBEAT_POLICY_VERSION:-1}" =~ ^[1-9][0-9]*$ ]]; then
  :
else
  fail "PUSH_HEARTBEAT_POLICY_VERSION must be a positive integer"
fi

printf 'Repository: %s\n' "$REPO_ROOT"
printf 'Compose:    %s\n' "$SERVER_DIR/compose.yaml"
printf 'Site:       %s\n' "${PUSH_SITE_ADDRESS:-http://localhost}"
printf 'Preflight OK.\n'
