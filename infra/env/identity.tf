# EKS Pod Identity gives each service its own IAM role through its Kubernetes service account.
# The AWS SDK gets short-lived credentials automatically, so no access keys are stored anywhere.
# Each role lists exact actions on exact resources, never "*".

locals {
  service_permissions = {
    post-service = [
      { actions = ["sns:Publish"], resources = [aws_sns_topic.events.arn] },
      { actions = ["s3:ListBucket"], resources = [aws_s3_bucket.media.arn] },
      { actions = ["s3:PutObject", "s3:GetObject"], resources = ["${aws_s3_bucket.media.arn}/media/uploads/*"] },
    ]
    user-service = [{ actions = ["sns:Publish"], resources = [aws_sns_topic.events.arn] }]
    feed-service = [{ actions = ["sqs:ReceiveMessage", "sqs:DeleteMessage"], resources = [aws_sqs_queue.feed.arn] }]
    notification-service = [
      { actions = ["sqs:ReceiveMessage", "sqs:DeleteMessage"], resources = [aws_sqs_queue.notification.arn] },
      { actions = ["dynamodb:PutItem", "dynamodb:Query"], resources = [aws_dynamodb_table.notifications.arn] },
    ]
  }
}

module "service_pod_identity" {
  for_each = local.service_permissions
  source   = "terraform-aws-modules/eks-pod-identity/aws"
  version  = "~> 2.10"

  name                 = "${var.name}-${each.key}"
  attach_custom_policy = true
  policy_statements    = each.value

  associations = {
    this = {
      cluster_name    = module.eks.cluster_name
      namespace       = "snapshot"
      service_account = each.key # the shared Helm chart names it after the service
    }
  }
}
