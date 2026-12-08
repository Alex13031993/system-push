#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
SERVER_DIR="$(cd -- "$SCRIPT_DIR/.." && pwd)"
COMPOSE=(docker compose --env-file "$SERVER_DIR/.env" -f "$SERVER_DIR/compose.yaml")

cat <<'EOF'
This script only performs the SERVER SIDE of a gateway failover exercise.

Before continuing:
  1. connect a physical/simulated Protocol v2 device,
  2. confirm normal delivery,
  3. observe which gateway owns its presence.

The script stops gateway-01, waits for the configured lease TTL plus margin,
then starts it again. You must verify device reconnect/routing/ACK separately.
EOF

read -r -p "Press Enter to stop gateway-01, or Ctrl-C to abort... "

"${COMPOSE[@]}" stop gateway-01

ttl="${GATEWAY_PRESENCE_TTL_SECONDS:-55}"
echo "gateway-01 stopped. Waiting ${ttl}s for lease/reconnect observation..."
sleep "$ttl"

"${COMPOSE[@]}" start gateway-01
"${COMPOSE[@]}" ps

cat <<'EOF'

Now verify:
  - current presence owner is not stale,
  - pending delivery reached the device,
  - stable sequence was preserved,
  - transport ACK was received,
  - old gateway did not reclaim the newer fenced session.
EOF
