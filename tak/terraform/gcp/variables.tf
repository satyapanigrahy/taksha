variable "service" {
  description = "Service name for Cloud Run"
  type        = string
}

variable "image" {
  description = "Container image, e.g. ghcr.io/owner/repo:latest (public)"
  type        = string
}

variable "project" {
  description = "Google Cloud project to deploy into (tak deploy passes gcloud's current one)"
  type        = string
}

variable "region" {
  type    = string
  default = "us-central1"
}

variable "port" {
  description = "Port the container listens on"
  type        = number
  default     = 8080
}

variable "cpu" {
  description = "Accepted for the same flags as other clouds; Cloud Run uses 1 CPU, billed only while serving"
  type        = number
  default     = 256
}

variable "memory" {
  description = "Memory in MiB"
  type        = number
  default     = 512
}
