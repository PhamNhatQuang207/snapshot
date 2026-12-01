# Events: services publish to one SNS topic, which copies each event to the queues whose filter
# matches. Nothing here depends on EKS, so Terraform can create it early. That helps because SNS
# filter changes can take up to 15 minutes to take full effect.

resource "aws_sns_topic" "events" {
  name = "${var.name}-events"
  # No KMS key: the AWS-managed SNS key's policy can't be edited, and a custom key would outlive
  # `destroy` (KMS keeps deleted keys for at least 7 days). Events carry only IDs and a time.
}

# --- feed-service queue ---------------------------------------------------------

resource "aws_sqs_queue" "feed_dlq" {
  name                      = "${var.name}-feed-dlq"
  message_retention_seconds = 1209600 # 14 days: moving to a standard DLQ doesn't reset a message's age
  sqs_managed_sse_enabled   = true
}

resource "aws_sqs_queue" "feed" {
  name                       = "${var.name}-feed"
  visibility_timeout_seconds = 30     # longer than the consumer's 15-second limit per message
  message_retention_seconds  = 345600 # 4 days
  sqs_managed_sse_enabled    = true

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.feed_dlq.arn
    maxReceiveCount     = 5
  })
}

# SNS needs permission to send to the queue. Only this topic gets it, not every topic in AWS.
resource "aws_sqs_queue_policy" "feed" {
  queue_url = aws_sqs_queue.feed.url
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "sns.amazonaws.com" }
      Action    = "sqs:SendMessage"
      Resource  = aws_sqs_queue.feed.arn
      Condition = { ArnEquals = { "aws:SourceArn" = aws_sns_topic.events.arn } }
    }]
  })
}

resource "aws_sns_topic_subscription" "feed" {
  topic_arn            = aws_sns_topic.events.arn
  protocol             = "sqs"
  endpoint             = aws_sqs_queue.feed.arn
  raw_message_delivery = true # the SQS body is exactly our event JSON, without the SNS wrapper
  filter_policy        = jsonencode({ event_type = ["post.created"] })

  # Without the policy, SNS would fail to deliver to this queue.
  depends_on = [aws_sqs_queue_policy.feed]
}
