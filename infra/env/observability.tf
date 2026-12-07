# --- Observability: metrics, logs, traces (docs/learn/18-observability.md) ----------------------
# Everything runs in the "monitoring" namespace with no persistent volumes: data lives in the pods
# and disappears at teardown, so nothing (like an EBS volume) can be left behind.
# Fixed settings per chart: helm-values/*.yaml. Shared with docker-compose: ../../observability/.

locals {
  observability_dir = "${path.module}/../../observability"
}

# Grafana's admin password, read with: terraform -chdir=infra/env output -raw grafana_password
resource "random_password" "grafana" {
  length  = 24
  special = false
}

# Grafana reads CloudWatch metrics (RDS, SQS, Lambda) for the "Snapshot AWS" dashboard.
module "grafana_pod_identity" {
  source  = "terraform-aws-modules/eks-pod-identity/aws"
  version = "~> 2.10"

  name                 = "${var.name}-grafana"
  attach_custom_policy = true
  policy_statements = [{
    # Read-only. These CloudWatch "list/read" actions don't support resource-level scoping, so "*".
    actions = [
      "cloudwatch:GetMetricData",
      "cloudwatch:GetMetricStatistics",
      "cloudwatch:ListMetrics",
      "cloudwatch:DescribeAlarmsForMetric",
      "ec2:DescribeRegions",
      "tag:GetResources",
    ]
    resources = ["*"]
  }]

  associations = {
    this = {
      cluster_name    = module.eks.cluster_name
      namespace       = "monitoring"
      service_account = "grafana" # set in helm-values/kube-prometheus-stack.yaml
    }
  }
}

resource "helm_release" "kube_prometheus_stack" {
  name             = "kube-prometheus-stack"
  repository       = "https://prometheus-community.github.io/helm-charts"
  chart            = "kube-prometheus-stack"
  version          = "94.5.0"
  namespace        = "monitoring"
  create_namespace = true

  values = [
    file("${path.module}/helm-values/kube-prometheus-stack.yaml"),
    yamlencode({
      # The same alert rule file docker-compose uses (tested by scripts/test-alerts.sh).
      additionalPrometheusRulesMap = {
        snapshot = yamldecode(file("${local.observability_dir}/prometheus/rules.yaml"))
      }
      grafana = {
        adminPassword = random_password.grafana.result
        # Fixed UIDs, the same as locally, so the dashboards' queries find their data sources.
        # Grafana expands $VAR / ${VAR} in provisioning files as environment variables; "$$" keeps a
        # literal "$" for Grafana's own variables. HCL turns "$${" into "${", hence "$$${" below.
        additionalDataSources = [
          {
            name = "Loki", uid = "loki", type = "loki"
            url  = "http://loki.monitoring.svc.cluster.local:3100"
            jsonData = {
              # A log line's trace_id becomes a link to the trace in Tempo.
              derivedFields = [{
                name          = "TraceID", matcherType = "label", matcherRegex = "trace_id"
                datasourceUid = "tempo", url = "$$${__value.raw}"
              }]
            }
          },
          {
            name = "Tempo", uid = "tempo", type = "tempo"
            url  = "http://tempo.monitoring.svc.cluster.local:3200"
            jsonData = {
              # "Logs for this span": Loki lines with the same trace ID from the same service.
              tracesToLogsV2 = {
                datasourceUid      = "loki"
                filterByTraceID    = true
                spanStartTimeShift = "-5m"
                spanEndTimeShift   = "5m"
                tags               = [{ key = "service.name", value = "service_name" }]
              }
              # "Related metrics" on a span: that service's request rate and p95 latency.
              tracesToMetrics = {
                datasourceUid      = "prometheus"
                spanStartTimeShift = "-5m"
                spanEndTimeShift   = "5m"
                tags               = [{ key = "service.name", value = "service" }]
                queries = [
                  { name = "Request rate", query = "sum by (http_route) (rate(http_server_request_duration_seconds_count{$$__tags}[5m]))" },
                  { name = "p95 latency", query = "histogram_quantile(0.95, sum by (le) (rate(http_server_request_duration_seconds_bucket{$$__tags}[5m])))" },
                ]
              }
            }
          },
          {
            # "default" auth = the AWS SDK's normal credential chain, which picks up Pod Identity.
            name     = "CloudWatch", uid = "cloudwatch", type = "cloudwatch"
            jsonData = { authType = "default", defaultRegion = var.region }
          },
        ]
        dashboards = {
          snapshot = {
            snapshot-services = { json = file("${local.observability_dir}/grafana/dashboards/snapshot-services.json") }
            snapshot-aws      = { json = file("${local.observability_dir}/grafana/dashboards-aws/snapshot-aws.json") }
          }
        }
      }
    }),
  ]

  # The Pod Identity link must exist before Grafana's pod starts (pods get credentials only at start).
  depends_on = [module.eks, helm_release.lb_controller, module.grafana_pod_identity]
}

resource "helm_release" "loki" {
  name       = "loki"
  repository = "https://grafana-community.github.io/helm-charts"
  chart      = "loki"
  version    = "21.6.6"
  namespace  = "monitoring"

  values     = [file("${path.module}/helm-values/loki.yaml")]
  depends_on = [helm_release.kube_prometheus_stack] # it creates the namespace
}

resource "helm_release" "tempo" {
  name       = "tempo"
  repository = "https://grafana-community.github.io/helm-charts"
  chart      = "tempo"
  version    = "3.2.1"
  namespace  = "monitoring"

  values     = [file("${path.module}/helm-values/tempo.yaml")]
  depends_on = [helm_release.kube_prometheus_stack]
}

resource "helm_release" "otel_collector" {
  name       = "otel-collector"
  repository = "https://open-telemetry.github.io/opentelemetry-helm-charts"
  chart      = "opentelemetry-collector"
  version    = "0.184.3"
  namespace  = "monitoring"

  values = [
    file("${path.module}/helm-values/otel-collector.yaml"),
    # The pipeline itself is the file docker-compose runs; only the backend addresses differ (env vars).
    yamlencode({ config = yamldecode(file("${local.observability_dir}/collector/config.yaml")) }),
  ]
  depends_on = [helm_release.kube_prometheus_stack]
}
