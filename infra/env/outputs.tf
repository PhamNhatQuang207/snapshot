output "vpc_id" {
  value = module.vpc.vpc_id
}

output "private_subnet_ids" {
  value = module.vpc.private_subnets
}

output "public_subnet_ids" {
  value = module.vpc.public_subnets
}

output "cluster_name" {
  value = module.eks.cluster_name
}

output "cluster_endpoint" {
  value = module.eks.cluster_endpoint
}

output "node_security_group_id" {
  value = module.eks.node_security_group_id
}

output "rds_endpoint" {
  value = aws_db_instance.db.address
}

output "redis_endpoint" {
  value = aws_elasticache_replication_group.redis.primary_endpoint_address
}

output "cloudfront_domain" {
  value = aws_cloudfront_distribution.this.domain_name
}

output "cloudfront_distribution_id" {
  value = aws_cloudfront_distribution.this.id
}

output "web_bucket" {
  value = aws_s3_bucket.web.bucket
}

output "post_service_target_group_arn" {
  value = aws_lb_target_group.post_service.arn
}

output "user_service_target_group_arn" {
  value = aws_lb_target_group.user_service.arn
}

output "feed_service_target_group_arn" {
  value = aws_lb_target_group.feed_service.arn
}

output "notification_service_target_group_arn" {
  value = aws_lb_target_group.notification_service.arn
}

output "events_topic_arn" {
  value = aws_sns_topic.events.arn
}

output "feed_queue_url" {
  value = aws_sqs_queue.feed.url
}

output "feed_dlq_url" {
  value = aws_sqs_queue.feed_dlq.url
}

output "notification_queue_url" {
  value = aws_sqs_queue.notification.url
}

output "notification_dlq_url" {
  value = aws_sqs_queue.notification_dlq.url
}

output "audit_queue_url" {
  value = aws_sqs_queue.audit.url
}

output "notifications_table" {
  value = aws_dynamodb_table.notifications.name
}

output "service_role_names" {
  description = "IAM role of each service, used to check its permissions."
  value       = { for name, identity in module.service_pod_identity : name => identity.iam_role_name }
}
