# Media uploads and thumbnailing: a private S3 bucket for originals and resized thumbnails,
# plus a Go Lambda triggered by uploads into media/uploads/. Everything here is created and
# destroyed with each session.

locals {
  thumbnail_zip_path = "${path.module}/../../lambdas/thumbnail/dist/thumbnail.zip"
}

resource "aws_s3_bucket" "media" {
  bucket        = "${var.name}-media-${data.aws_caller_identity.current.account_id}"
  force_destroy = true # session media is throwaway; lets `make down` delete a non-empty bucket
}

resource "aws_s3_bucket_public_access_block" "media" {
  bucket                  = aws_s3_bucket.media.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_cloudfront_origin_access_control" "media" {
  name                              = "${var.name}-media"
  origin_access_control_origin_type = "s3"
  signing_behavior                  = "always"
  signing_protocol                  = "sigv4"
}

# Only CloudFront may read /media/* objects via Origin Access Control.
resource "aws_s3_bucket_policy" "media" {
  bucket = aws_s3_bucket.media.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "cloudfront.amazonaws.com" }
      Action    = "s3:GetObject"
      Resource  = "${aws_s3_bucket.media.arn}/media/*"
      Condition = { StringEquals = { "AWS:SourceArn" = aws_cloudfront_distribution.this.arn } }
    }]
  })
}

# Browsers upload directly via presigned PUT URLs from the CloudFront origin.
resource "aws_s3_bucket_cors_configuration" "media" {
  bucket = aws_s3_bucket.media.id

  cors_rule {
    allowed_headers = ["*"]
    allowed_methods = ["GET", "HEAD", "PUT"]
    allowed_origins = ["https://${aws_cloudfront_distribution.this.domain_name}"]
    expose_headers  = ["ETag"]
    max_age_seconds = 3600
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "media" {
  bucket = aws_s3_bucket.media.id

  rule {
    id     = "abort-incomplete-multipart-uploads"
    status = "Enabled"

    filter {}

    abort_incomplete_multipart_upload {
      days_after_initiation = 1
    }
  }
}

# Failed async Lambda invocations land here after retries for inspection.
resource "aws_sqs_queue" "thumbnail_dlq" {
  name                      = "${var.name}-thumbnail-dlq"
  message_retention_seconds = 1209600 # 14 days
  sqs_managed_sse_enabled   = true
}

# Explicit log group owned by Terraform so `make down` destroys logs cleanly.
resource "aws_cloudwatch_log_group" "thumbnail" {
  name              = "/aws/lambda/${var.name}-thumbnail"
  retention_in_days = 7
}

resource "aws_iam_role" "thumbnail_lambda" {
  name = "${var.name}-thumbnail-lambda"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

# Least-privilege permissions: read only media/uploads/*, write only media/thumbs/*,
# preventing any possibility of writing back to the watched prefix.
resource "aws_iam_role_policy" "thumbnail_lambda" {
  name = "${var.name}-thumbnail-lambda"
  role = aws_iam_role.thumbnail_lambda.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = "s3:GetObject"
        Resource = "${aws_s3_bucket.media.arn}/media/uploads/*"
      },
      {
        Effect   = "Allow"
        Action   = "s3:PutObject"
        Resource = "${aws_s3_bucket.media.arn}/media/thumbs/*"
      },
      {
        Effect   = "Allow"
        Action   = "sqs:SendMessage"
        Resource = aws_sqs_queue.thumbnail_dlq.arn
      },
      {
        Effect   = "Allow"
        Action   = ["logs:CreateLogStream", "logs:PutLogEvents"]
        Resource = "${aws_cloudwatch_log_group.thumbnail.arn}:*"
      },
    ]
  })
}

resource "aws_lambda_function" "thumbnail" {
  function_name    = "${var.name}-thumbnail"
  role             = aws_iam_role.thumbnail_lambda.arn
  runtime          = "provided.al2023"
  handler          = "bootstrap"
  architectures    = ["arm64"]
  memory_size      = 512
  timeout          = 30
  filename         = local.thumbnail_zip_path
  source_code_hash = fileexists(local.thumbnail_zip_path) ? filebase64sha256(local.thumbnail_zip_path) : null

  depends_on = [
    aws_cloudwatch_log_group.thumbnail,
    aws_iam_role_policy.thumbnail_lambda,
  ]
}

resource "aws_lambda_function_event_invoke_config" "thumbnail" {
  function_name          = aws_lambda_function.thumbnail.function_name
  maximum_retry_attempts = 2

  destination_config {
    on_failure {
      destination = aws_sqs_queue.thumbnail_dlq.arn
    }
  }
}

resource "aws_lambda_permission" "s3_thumbnail" {
  statement_id   = "AllowExecutionFromS3Bucket"
  action         = "lambda:InvokeFunction"
  function_name  = aws_lambda_function.thumbnail.function_name
  principal      = "s3.amazonaws.com"
  source_arn     = aws_s3_bucket.media.arn
  source_account = data.aws_caller_identity.current.account_id
}

# Trigger only on media/uploads/ so thumbnail writes under media/thumbs/ never loop.
resource "aws_s3_bucket_notification" "media" {
  bucket = aws_s3_bucket.media.id

  lambda_function {
    lambda_function_arn = aws_lambda_function.thumbnail.arn
    events              = ["s3:ObjectCreated:*"]
    filter_prefix       = "media/uploads/"
  }

  depends_on = [aws_lambda_permission.s3_thumbnail]
}
