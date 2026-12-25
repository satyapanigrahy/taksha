output "cluster_name" {
  value = aws_ecs_cluster.this.name
}

output "service_name" {
  value = aws_ecs_service.app.name
}

output "region" {
  value = var.region
}

output "log_group" {
  value = aws_cloudwatch_log_group.app.name
}

output "image" {
  value = var.image
}

output "port" {
  value = var.port
}
