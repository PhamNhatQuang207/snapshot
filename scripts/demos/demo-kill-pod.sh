#!/usr/bin/env bash
# Demo 2: Kill one live feed-service pod during steady CloudFront GET /api/feed traffic and prove
# 0% failed requests (rate==0) thanks to preStop sleep 10, ALB pod readiness gate, and 2 replicas.
# Also inspects PodDisruptionBudgets across all 4 services.
# Usage: scripts/demos/demo-kill-pod.sh [base_url]
set -euo pipefail
source "$(dirname "$0")/lib.sh"

base_url="$(demo_resolve_base_url "${1:-}")"
vus="${VUS:-8}"
duration="${DURATION:-75s}"

echo "Target: $base_url (MODE=steady, VUS=$vus, DURATION=$duration)"
bob_token="$(demo_get_bob_token "$base_url")"

if ! demo_is_local_url "$base_url"; then
  echo "--- PodDisruptionBudgets across all 4 services ---"
  kubectl -n snapshot get pdb
  ready_count="$(kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service --field-selector=status.phase=Running --no-headers | wc -l | tr -d ' ')"
  if [ "$ready_count" -lt 2 ]; then
    echo "Expected at least 2 running feed-service pods before kill-pod demo, got $ready_count" >&2
    exit 1
  fi
fi

docker_net=()
if demo_is_local_url "$base_url"; then
  docker_net=(--network host)
fi

BASE_URL="$base_url" TOKEN="$bob_token" MODE=steady VUS="$vus" DURATION="$duration" \
  docker run --rm "${docker_net[@]}" \
    -v "$DEMO_ROOT_DIR/scripts/demos:/demos:ro" \
    -e BASE_URL -e TOKEN -e MODE -e VUS -e DURATION \
    "$DEMO_K6_IMAGE" run /demos/load-feed.js &
k6_pid=$!

sleep 15
if ! demo_is_local_url "$base_url"; then
  victim="$(kubectl -n snapshot get pods -l app.kubernetes.io/name=feed-service -o jsonpath='{.items[0].metadata.name}')"
  echo "--- Deleting live pod $victim mid-traffic ---"
  kubectl -n snapshot delete pod "$victim" --wait=false
  kubectl -n snapshot rollout status deploy/feed-service --timeout=120s
  kubectl -n snapshot get pdb
else
  echo "--- Local mode: restarting one feed-service container ---"
  docker compose -f "$DEMO_ROOT_DIR/docker-compose.yml" restart feed-service
fi

wait "$k6_pid"
echo "Zero-downtime check PASSED: k6 exited 0 (http_req_failed == 0%)."
