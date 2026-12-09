variable "region" {
  type    = string
  default = "ap-southeast-1"
}

variable "name" {
  description = "Prefix for resource names."
  type        = string
  default     = "snapshot"
}

variable "github_repo_url" {
  description = "Public Git repo Argo CD watches."
  type        = string
  default     = "https://github.com/PhamNhatQuang207/snapshot.git"
}

variable "admin_ssh_public_key_path" {
  description = "Public half of the SSH key used to log in to the admin box (Ansible and the owner)."
  type        = string
  default     = "~/.ssh/id_ed25519.pub"
}
