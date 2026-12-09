#!/usr/bin/env bash
# Demo 1: Drive real GET /api/feed load through CloudFront (or localhost) with Dockerized k6
# so feed-service HPA scales out above 2 replicas and back down to 2 afterwards.
# Usage: scripts/demos/demo-hpa.sh [base_url]
set -euo pipefail
source "$(dirname "$0")/lib.sh"

base_url="$(demo_resolve_base_url "${1:-}")"
max_vus="${MAX_VUS:-50}"
hold_duration="${HOLD_DURATION:-2m}"

echo "Target: $base_url (MODE=hpa, MAX_VUS=$max_vus, HOLD_DURATION=$hold_duration)"
bob_token="$(demo_get_bob_token "$base_url")"

watch_pid=""
cleanup() {
  if [ -n "$watch_pid" ]; then
    kill "$watch_pid" 2>/dev/null || true
    wait "$watch_pid" 2>/dev/null || true
  fi
}
trap cleanup EXIT

if ! demo_is_local_url "$base_url"; then
  echo "--- Baseline HPA & pods ---"
  kubectl -n snapshot get hpa feed-service
  kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service
  (
    while true; do
      sleep 15
      printf '[%s] ' "$(date +%H:%M:%S)"
      kubectl -n snapshot get hpa feed-service --no-headers || true
    done
  ) &
  watch_pid=$!
fi

docker_net=()
if demo_is_local_url "$base_url"; then
  docker_net=(--network host)
fi

# Pass TOKEN via env inheritance so ps aux never displays the JWT.
BASE_URL="$base_url" TOKEN="$bob_token" MODE=hpa MAX_VUS="$max_vus" HOLD_DURATION="$hold_duration" \
  docker run --rm "${docker_net[@]}" \
    -v "$DEMO_ROOT_DIR/scripts/demos:/demos:ro" \
    -e BASE_URL -e TOKEN -e MODE -e MAX_VUS -e HOLD_DURATION \
    "$DEMO_K6_IMAGE" run /demos/load-feed.js

if ! demo_is_local_url "$base_url"; then
  echo "--- Load ended; waiting up to 180s for HPA scale-in back to 2 pods ---"
  kubectl -n argocd get application feed-service || true
  for _ in $(seq 1 12); do
    sleep 15
    printf '[%s] ' "$(date +%H:%M:%S)"
    kubectl -n snapshot get hpa feed-service --no-headers
    replicas="$(kubectl -n snapshot get hpa feed-service -o jsonpath='{.status.currentReplicas}')"
    if [ "$replicas" = "2" ]; then
      echo "HPA scaled back in cleanly to 2 replicas."
      break
    fi
  done
  kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service
fi
