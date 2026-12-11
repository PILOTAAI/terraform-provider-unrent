# Split an import id into the attributes that name the resource (its identity).
output "cron_parts" {
  # { environment = "production", service = "web", name = "nightly" }
  value = provider::unrent::parse_id("unrent_cron", "production/web/nightly")
}
