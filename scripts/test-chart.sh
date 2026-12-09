#!/usr/bin/env bash
# Verify the shared service Helm chart renders valid manifests across all four services:
# - feed-service enables HPA (autoscaling/v2), PDB (policy/v1), and omits Deployment.spec.replicas
#   so Argo CD selfHeal never fights HPA.
# - post/user/notification services render Deployment.spec.replicas: 2, PDB, and no HPA.
# - Disabling hpa or pdb toggles restores Deployment.spec.replicas and omits the disabled objects.
set -euo pipefail
cd "$(dirname "$0")/.."

chart="deploy/charts/service"

extract_deployment_spec() {
  awk '
    /^---/ { in_dep = 0; in_spec = 0 }
    /^kind: Deployment$/ { in_dep = 1 }
    in_dep && /^spec:$/ { in_spec = 1; next }
    in_spec && /^[a-zA-Z]/ { in_spec = 0 }
    in_spec { print }
  '
}

assert_contains() {
  local name="$1" pattern="$2" text="$3"
  if ! grep -Eq "$pattern" <<<"$text"; then
    echo "FAIL [$name]: expected pattern '$pattern'" >&2
    exit 1
  fi
}

assert_not_contains() {
  local name="$1" pattern="$2" text="$3"
  if grep -Eq "$pattern" <<<"$text"; then
    echo "FAIL [$name]: unexpected pattern '$pattern'" >&2
    exit 1
  fi
}

for svc in feed-service post-service user-service notification-service; do
  helm lint "$chart" -f "deploy/values/${svc}.yaml" >/dev/null
  rendered="$(helm template "$svc" "$chart" -f "deploy/values/${svc}.yaml")"
  dep_spec="$(extract_deployment_spec <<<"$rendered")"

  assert_contains "$svc has PDB" '^kind: PodDisruptionBudget$' "$rendered"
  assert_contains "$svc PDB minAvailable" '^\s*minAvailable: 1$' "$rendered"

  if [ "$svc" = "feed-service" ]; then
    assert_contains "feed has HPA" '^kind: HorizontalPodAutoscaler$' "$rendered"
    assert_contains "feed HPA apiVersion" '^apiVersion: autoscaling/v2$' "$rendered"
    assert_contains "feed HPA minReplicas" '^\s*minReplicas: 2$' "$rendered"
    assert_contains "feed HPA maxReplicas" '^\s*maxReplicas: 6$' "$rendered"
    assert_contains "feed HPA cpu target" '^\s*averageUtilization: 70$' "$rendered"
    assert_contains "feed HPA scaleDown stabilization" '^\s*stabilizationWindowSeconds: 60$' "$rendered"
    assert_not_contains "feed Deployment omits replicas" '^\s*replicas:' "$dep_spec"
  else
    assert_not_contains "$svc has no HPA" '^kind: HorizontalPodAutoscaler$' "$rendered"
    assert_contains "$svc Deployment has replicas: 2" '^\s*replicas: 2$' "$dep_spec"
  fi
  echo "ok   $svc default render"
done

feed_no_hpa="$(helm template feed-service "$chart" -f deploy/values/feed-service.yaml --set hpa.enabled=false)"
assert_not_contains "feed --set hpa.enabled=false omits HPA" '^kind: HorizontalPodAutoscaler$' "$feed_no_hpa"
assert_contains "feed --set hpa.enabled=false restores replicas" '^\s*replicas: 2$' "$(extract_deployment_spec <<<"$feed_no_hpa")"
echo "ok   feed-service with hpa.enabled=false"

feed_no_pdb="$(helm template feed-service "$chart" -f deploy/values/feed-service.yaml --set pdb.enabled=false)"
assert_not_contains "feed --set pdb.enabled=false omits PDB" '^kind: PodDisruptionBudget$' "$feed_no_pdb"
echo "ok   feed-service with pdb.enabled=false"
