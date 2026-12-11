data "unrent_service_config" "web" {
  environment = "production"
  service     = "web"
}

# Where each effective variable comes from (service, environment or project).
output "web_variable_layers" {
  value = { for v in data.unrent_service_config.web.variables : v.name => v.from }
}
