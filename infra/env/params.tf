# Values CI needs (Task 10) to publish the website, stored in SSM Parameter Store.
# They change on every `make up` (new bucket contents, new CloudFront ID and domain),
# so CI reads them at run time instead of hard-coding them.

resource "aws_ssm_parameter" "web_bucket" {
  name  = "/${var.name}/web_bucket"
  type  = "String"
  value = aws_s3_bucket.web.bucket
}

resource "aws_ssm_parameter" "cloudfront_distribution_id" {
  name  = "/${var.name}/cloudfront_distribution_id"
  type  = "String"
  value = aws_cloudfront_distribution.this.id
}

resource "aws_ssm_parameter" "cloudfront_domain" {
  name  = "/${var.name}/cloudfront_domain"
  type  = "String"
  value = aws_cloudfront_distribution.this.domain_name
}

# Login settings the website is built with (scripts/deploy-frontend.sh), as VITE_AUTH_*.
resource "aws_ssm_parameter" "auth_authority" {
  name  = "/${var.name}/auth_authority"
  type  = "String"
  value = local.auth_issuer
}

resource "aws_ssm_parameter" "auth_client_id" {
  name  = "/${var.name}/auth_client_id"
  type  = "String"
  value = aws_cognito_user_pool_client.web.id
}

resource "aws_ssm_parameter" "auth_logout_url" {
  name  = "/${var.name}/auth_logout_url"
  type  = "String"
  value = local.auth_logout_url
}
