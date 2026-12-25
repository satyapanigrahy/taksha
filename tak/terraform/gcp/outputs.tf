output "url" {
  value = google_cloud_run_v2_service.app.uri
}

output "service_name" {
  value = google_cloud_run_v2_service.app.name
}

output "region" {
  value = var.region
}

output "image" {
  value = var.image
}

output "port" {
  value = var.port
}
