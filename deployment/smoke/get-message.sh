#!/usr/bin/env bash
set -euo pipefail

: "${PUSH_BASE_URL:?Set PUSH_BASE_URL}"
: "${MESSAGE_ID:?Set MESSAGE_ID}"

curl \
  --fail-with-body \
  --silent \
  --show-error \
  "${PUSH_BASE_URL}/v1/messages/${MESSAGE_ID}"

echo
