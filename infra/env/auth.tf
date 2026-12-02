# Login: an Amazon Cognito user pool (the user directory), its hosted login pages, and the
# browser app's client. The services never call Cognito: they check token signatures against
# the pool's public keys (JWKS), fetched over HTTPS through the NAT, so pods need no IAM for it.
# Everything here is created and destroyed with the rest of this layer, demo users included.

# Essentials tier: free up to 10,000 monthly active users, and required for managed login v2.
resource "aws_cognito_user_pool" "this" {
  name           = var.name
  user_pool_tier = "ESSENTIALS"

  # Off, so `terraform destroy` can delete the pool every session.
  deletion_protection = "INACTIVE"

  # Sign-up picks a username (it becomes the Snapshot username); "Alice" and "alice" are one user.
  username_configuration {
    case_sensitive = false
  }

  # Anyone can sign up, with an email address that Cognito verifies by sending a code.
  admin_create_user_config {
    allow_admin_create_user_only = false
  }
  auto_verified_attributes = ["email"]
  schema {
    name                = "email"
    attribute_data_type = "String"
    required            = true
    mutable             = true
    string_attribute_constraints {
      min_length = 1
      max_length = 256
    }
  }

  # Cognito's own sender: about 50 emails a day for free, plenty for a demo.
  email_configuration {
    email_sending_account = "COGNITO_DEFAULT"
  }

  account_recovery_setting {
    recovery_mechanism {
      name     = "verified_email"
      priority = 1
    }
  }
}

# A random suffix: a deleted domain can stay reserved for a while, and the next `make up`
# must not collide with it.
resource "random_string" "auth_domain" {
  length  = 6
  lower   = true
  upper   = false
  numeric = false
  special = false
}

# The hosted login pages, at https://snapshot-xxxxxx.auth.<region>.amazoncognito.com.
resource "aws_cognito_user_pool_domain" "this" {
  domain                = "${var.name}-${random_string.auth_domain.result}"
  user_pool_id          = aws_cognito_user_pool.this.id
  managed_login_version = 2 # the newer "managed login" pages, not the classic hosted UI
}

# The browser app. Public client (no secret): code in a browser can't keep one, so it uses
# the authorization code flow with PKCE instead.
resource "aws_cognito_user_pool_client" "web" {
  name         = "${var.name}-web"
  user_pool_id = aws_cognito_user_pool.this.id

  generate_secret                      = false
  allowed_oauth_flows_user_pool_client = true
  allowed_oauth_flows                  = ["code"]
  allowed_oauth_scopes                 = ["openid", "profile"]
  supported_identity_providers         = ["COGNITO"]
  callback_urls                        = ["https://${aws_cloudfront_distribution.this.domain_name}/"]
  logout_urls                          = ["https://${aws_cloudfront_distribution.this.domain_name}/"]

  # USER_SRP_AUTH: the login page's username + password sign-in (SRP proves the password without
  # sending it). REFRESH_TOKEN_AUTH: silent renewal. ADMIN_USER_PASSWORD_AUTH: only callers with
  # IAM credentials (the seed script). The plain-password USER_PASSWORD_AUTH stays off.
  explicit_auth_flows = ["ALLOW_USER_SRP_AUTH", "ALLOW_REFRESH_TOKEN_AUTH", "ALLOW_ADMIN_USER_PASSWORD_AUTH"]

  # "Wrong password" and "no such user" look the same, so the login page can't be used to
  # find out who has an account.
  prevent_user_existence_errors = "ENABLED"
}

# Managed login v2 shows nothing until the client has a style; Cognito's default one is fine.
resource "aws_cognito_managed_login_branding" "web" {
  user_pool_id                = aws_cognito_user_pool.this.id
  client_id                   = aws_cognito_user_pool_client.web.id
  use_cognito_provided_values = true
}

# One shared password for the demo users. It lives only in Terraform state (private, encrypted
# bucket); read it with `terraform -chdir=infra/env output -raw demo_password`.
# At least one of each character class, to meet Cognito's default password policy.
resource "random_password" "demo" {
  length      = 20
  min_lower   = 1
  min_upper   = 1
  min_numeric = 1
  min_special = 1
}

# Demo users, ready to log in (email already verified, no welcome email, no forced password change).
resource "aws_cognito_user" "demo" {
  for_each = toset(["alice", "bob"])

  user_pool_id   = aws_cognito_user_pool.this.id
  username       = each.key
  password       = random_password.demo.result # a permanent password: the user is CONFIRMED
  message_action = "SUPPRESS"

  attributes = {
    email          = "${each.key}@example.com"
    email_verified = "true"
  }
}

locals {
  # The `iss` in every token from this pool, and where its signing keys are published
  # (<issuer>/.well-known/jwks.json, the services' default JWKS URL).
  auth_issuer = "https://${aws_cognito_user_pool.this.endpoint}"
  # Cognito's logout page isn't in its discovery document, so the frontend is told about it.
  auth_logout_url = "https://${aws_cognito_user_pool_domain.this.domain}.auth.${var.region}.amazoncognito.com/logout"
}
