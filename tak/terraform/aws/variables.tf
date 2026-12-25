variable "service" {
  description = "Service name; also names the cluster, role and log group"
  type        = string
}

variable "image" {
  description = "Container image, e.g. ghcr.io/owner/repo:latest"
  type        = string
}

variable "region" {
  type    = string
  default = "us-east-1"
}

variable "port" {
  description = "Port the container listens on"
  type        = number
  default     = 8080
}

variable "cpu" {
  description = "Fargate CPU units (256 = 0.25 vCPU)"
  type        = number
  default     = 256
}

variable "memory" {
  description = "Fargate memory in MiB"
  type        = number
  default     = 512
}

variable "allowed_cidrs" {
  description = "Who may reach the port"
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "registry_secret_arn" {
  description = "Secrets Manager ARN with {username, password} for a private registry; empty for a public image"
  type        = string
  default     = ""
}

variable "budget_email" {
  description = "Email for a monthly AWS budget alert; empty for none"
  type        = string
  default     = ""
}

variable "budget_usd" {
  type    = number
  default = 10
}
