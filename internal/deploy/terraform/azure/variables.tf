variable "service" {
  description = "Service name; also names the resource group and environment"
  type        = string
}

variable "image" {
  description = "Container image, e.g. ghcr.io/owner/repo:latest (public)"
  type        = string
}

variable "subscription_id" {
  description = "Azure subscription to deploy into (tak deploy passes the signed-in one)"
  type        = string
}

variable "region" {
  type    = string
  default = "eastus"
}

variable "port" {
  description = "Port the container listens on"
  type        = number
  default     = 8080
}

variable "cpu" {
  description = "CPU units, 1024 per core (256 = 0.25 core); Container Apps pairs 0.25 core with 0.5Gi"
  type        = number
  default     = 256
}

variable "memory" {
  description = "Memory in MiB"
  type        = number
  default     = 512
}
