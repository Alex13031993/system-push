#!/usr/bin/env bash
set -euo pipefail

: "${PUSH_BASE_URL:?Set PUSH_BASE_URL, e.g. https://push.example.com}"
: "${PROJECT_ID:?Set PROJECT_ID}"
: "${INSTALLATION_ID:?Set INSTALLATION_ID}"

title="${TITLE:-Deployment smoke test}"
body="${BODY:-Message delivered by deployment smoke script}"
ttl="${TTL_SECONDS:-300}"
priority="${PRIORITY:-high}"
idempotency="${IDEMPOTENCY_KEY:-deploy-smoke-$(date -u +%Y%m%dT%H%M%SZ)-$$}"

payload="$(
  cat <<JSON
{
  "project_id": "${PROJECT_ID}",
  "target": {
    "installation_id": "${INSTALLATION_ID}"
  },
  "notification": {
    "title": "${title}",
    "body": "${body}",
    "channel_id": "deployment-smoke"
  },
  "data": {
    "type": "deployment_smoke"
  },
  "ttl_seconds": ${ttl},
  "priority": "${priority}",
  "collapse_key": "deployment-smoke"
}
JSON
)"

echo "POST ${PUSH_BASE_URL}/v1/messages:send"
echo "Idempotency-Key: ${idempotency}"

curl \
  --fail-with-body \
  --silent \
  --show-error \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: ${idempotency}" \
  -d "$payload" \
  "${PUSH_BASE_URL}/v1/messages:send"

echo
