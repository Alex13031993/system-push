#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/../server" && pwd)"

if [[ -f "$SERVER_DIR/.env" ]]; then
  set -a
  # shellcheck source=/dev/null
  source "$SERVER_DIR/.env"
  set +a
fi

base="${PUSH_BASE_URL:-${PUSH_SITE_ADDRESS:-http://localhost}}"

# Local compose often publishes port 8088 while site address is http://localhost.
if [[ "$base" == "http://localhost" && "${PUSH_HTTP_PORT:-80}" != "80" ]]; then
  base="http://localhost:${PUSH_HTTP_PORT}"
fi

echo "Checking $base/healthz"
curl --fail --silent --show-error "$base/healthz"
echo
echo "Server health OK."
