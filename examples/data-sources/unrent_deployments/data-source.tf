data "unrent_deployments" "web" {
  environment = "production"
  service     = "web"
}

output "web_last_failed_deployment" {
  value = try([for d in data.unrent_deployments.web.deployments : d if d.state == "failed"][0], null)
}
