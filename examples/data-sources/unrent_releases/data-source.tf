data "unrent_releases" "web" {
  environment = "production"
  service     = "web"
}

output "web_live_digest" {
  value = data.unrent_releases.web.live_digest
}
