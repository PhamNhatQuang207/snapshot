#!/usr/bin/env bash
# Unit-test the Prometheus alert rules (observability/prometheus/rules.yaml) with promtool, using
# the same Prometheus version as docker-compose and the EKS chart. Needs Docker only.
set -euo pipefail
cd "$(dirname "$0")/.."
docker run --rm -v "$PWD/observability/prometheus:/w:ro" -w /w --entrypoint promtool \
  prom/prometheus:v3.16.0 test rules rules_test.yaml
