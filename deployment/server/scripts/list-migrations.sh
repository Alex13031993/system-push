#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
REPO_ROOT="$(cd -- "$SERVER_DIR/../.." && pwd)"

find "$REPO_ROOT/migrations" \
  -maxdepth 1 \
  -type f \
  -name '*.sql' \
  -printf '%f\n' \
  | sort

cat <<'EOF'

Fresh PostgreSQL volumes apply these automatically.

Existing volumes DO NOT. Do not blindly replay all migrations against an
existing production database. Apply only the migrations required by the exact
release, in numeric order, after backup and according to repository release
notes.
EOF
