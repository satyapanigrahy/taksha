output "url" {
  value = "https://${azurerm_container_app.app.ingress[0].fqdn}"
}

output "service_name" {
  value = azurerm_container_app.app.name
}

output "resource_group" {
  value = azurerm_resource_group.this.name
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
