#!/usr/bin/env bash
# api_routes.sh — read-only contract smoke probe for the REST surface.
#
# Why: handler unit tests call the handler directly, and even router-level
# tests run in-process. Neither notices that the RUNNING binary predates the
# source. This probes the live server and fails on any documented endpoint
# that answers 404, is unreachable, or errors 5xx.
#
# SAFETY: GET only. Never POSTs /run (would trigger a real pipeline and open a
# real PR) and never DELETEs /failures. Safe against a live dev server.
#
# Guards: I6, G5.5 (validate the instrument), G3.2 (no state change).

set -uo pipefail

BASE="${AILOOP_BASE_URL:-http://127.0.0.1:8080}"
PIPELINE="${AILOOP_TEST_PIPELINE:-news_blog}"
failures=0

check() {
  local path="$1" code
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "${BASE}${path}")
  case "$code" in
    404) printf 'FAIL  %-52s %s  route missing or stale binary\n' "$path" "$code"
         failures=$((failures + 1)) ;;
    000) printf 'FAIL  %-52s %s  server unreachable\n' "$path" "$code"
         failures=$((failures + 1)) ;;
    5*)  printf 'FAIL  %-52s %s  handler error\n' "$path" "$code"
         failures=$((failures + 1)) ;;
    *)   printf 'ok    %-52s %s\n' "$path" "$code" ;;
  esac
}

printf 'Probing %s (pipeline=%s)\n\n' "$BASE" "$PIPELINE"

check "/version"
check "/health"
check "/api/v1/pipelines"
check "/api/v1/pipelines/${PIPELINE}"
check "/api/v1/pipelines/${PIPELINE}/memory?limit=5"
check "/api/v1/pipelines/${PIPELINE}/runs?limit=5"
check "/api/v1/schedule/status"
check "/api/v1/budget"
check "/api/v1/drafts"
check "/api/v1/templates"
check "/api/v1/logs?lines=2"

# Run detail is not probed: it needs a real run id, and a synthetic one would
# 404 legitimately. Covered by TestRouter_RunsIsReachable.

printf '\n'
if [ "$failures" -gt 0 ]; then
  printf '%d endpoint(s) failed.\n' "$failures"
  printf 'If the source has the routes: ./scripts/build.sh, then restart the dashboard.\n'
  exit 1
fi
printf 'All probed endpoints reachable.\n'
