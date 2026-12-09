# Admin box (bastion): one small EC2 in a public subnet that Ansible (ansible/) configures.
# From it the owner runs kubectl/helm against EKS and psql into the private RDS database.
# It lives and dies with the session like everything else in this layer.

# Latest Amazon Linux 2023, from AWS's public parameter: no hard-coded AMI ID that goes stale.
data "aws_ssm_parameter" "al2023" {
  name = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64"
}

# The owner's current public IP, looked up on every plan, so SSH opens to one address only and
# follows the owner between networks without passing anything to `make up` or `make down`.
data "http" "my_ip" {
  url = "https://checkip.amazonaws.com"
}

locals {
  admin_ssh_cidr = "${chomp(data.http.my_ip.response_body)}/32"
}

# The laptop's public key; Ansible and the owner log in with the matching private key.
resource "aws_key_pair" "admin" {
  key_name   = "${var.name}-admin"
  public_key = file(pathexpand(var.admin_ssh_public_key_path))
}

resource "aws_security_group" "admin" {
  name        = "${var.name}-admin"
  description = "Admin box: SSH from the owner IP only" # AWS allows no apostrophes here
  vpc_id      = module.vpc.vpc_id
}

resource "aws_vpc_security_group_ingress_rule" "admin_ssh" {
  security_group_id = aws_security_group.admin.id
  cidr_ipv4         = local.admin_ssh_cidr
  ip_protocol       = "tcp"
  from_port         = 22
  to_port           = 22
}

# Out to anywhere: package mirrors, kubectl/helm downloads, the EKS API and AWS APIs.
resource "aws_vpc_security_group_egress_rule" "admin_all" {
  security_group_id = aws_security_group.admin.id
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
}

# The database firewall gains one door: Postgres from the admin box (for psql).
resource "aws_vpc_security_group_ingress_rule" "db_from_admin" {
  security_group_id            = aws_security_group.db.id
  referenced_security_group_id = aws_security_group.admin.id
  ip_protocol                  = "tcp"
  from_port                    = 5432
  to_port                      = 5432
}

# Inside the VPC the EKS API name resolves to the control plane's private addresses, which only
# accept the cluster security group's members: let the admin box in on 443 for kubectl/helm.
resource "aws_vpc_security_group_ingress_rule" "eks_api_from_admin" {
  security_group_id            = module.eks.cluster_security_group_id
  referenced_security_group_id = aws_security_group.admin.id
  ip_protocol                  = "tcp"
  from_port                    = 443
  to_port                      = 443
}

# The box's own AWS identity (no access keys on disk): EC2 hands it short-lived credentials.
resource "aws_iam_role" "admin" {
  name = "${var.name}-admin"
  assume_role_policy = jsonencode({
    Version   = "2012-10-17"
    Statement = [{ Effect = "Allow", Principal = { Service = "ec2.amazonaws.com" }, Action = "sts:AssumeRole" }]
  })
}

resource "aws_iam_role_policy" "admin" {
  name = "admin-box"
  role = aws_iam_role.admin.id
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      # `aws eks update-kubeconfig` reads the cluster's endpoint and certificate.
      { Effect = "Allow", Action = ["eks:DescribeCluster"], Resource = [module.eks.cluster_arn] },
      # The DB connection strings, so psql on the box needs nothing copied from the laptop.
      {
        Effect   = "Allow"
        Action   = ["secretsmanager:GetSecretValue"]
        Resource = [aws_secretsmanager_secret.post_service_db.arn, aws_secretsmanager_secret.user_service_db.arn]
      },
    ]
  })
}

resource "aws_iam_instance_profile" "admin" {
  name = "${var.name}-admin"
  role = aws_iam_role.admin.name
}

# Inside Kubernetes the role is a cluster admin: it is the admin box. Production would grant a
# narrower policy (or namespace scope) and keep full admin for break-glass access only.
resource "aws_eks_access_entry" "admin" {
  cluster_name  = module.eks.cluster_name
  principal_arn = aws_iam_role.admin.arn
}

resource "aws_eks_access_policy_association" "admin" {
  cluster_name  = module.eks.cluster_name
  principal_arn = aws_iam_role.admin.arn
  policy_arn    = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSClusterAdminPolicy"

  access_scope {
    type = "cluster"
  }

  depends_on = [aws_eks_access_entry.admin]
}

resource "aws_instance" "admin" {
  ami                         = data.aws_ssm_parameter.al2023.value
  instance_type               = "t3.micro" # free-tier eligible; the box only runs CLI tools
  subnet_id                   = module.vpc.public_subnets[0]
  associate_public_ip_address = true # reachable for SSH without an Elastic IP (~$0.005/h)
  key_name                    = aws_key_pair.admin.key_name
  vpc_security_group_ids      = [aws_security_group.admin.id]
  iam_instance_profile        = aws_iam_instance_profile.admin.name

  # IMDSv2 only: credentials from the metadata service need a session token, which blocks
  # the classic SSRF trick of reading them with a single GET.
  metadata_options {
    http_tokens = "required"
  }

  root_block_device {
    encrypted             = true
    delete_on_termination = true # no orphaned disk after `make down`
  }

  tags = {
    Name = "${var.name}-admin"
    role = "admin" # the Ansible dynamic inventory finds the box by this tag
  }
}
