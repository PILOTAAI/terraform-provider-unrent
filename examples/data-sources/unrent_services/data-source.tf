data "unrent_services" "production" {
  environment = "production"
}

output "services_not_running" {
  value = [for s in data.unrent_services.production.services : s.id if s.state != "running"]
}
