resource "unrent_cron" "cleanup" {
  environment = "production"
  service     = unrent_service.web.name
  name        = "cleanup"
  schedule    = "0 3 * * *" # 5 fields, UTC
  command     = ["node", "scripts/cleanup.js"]
  timeout_s   = 600
}
