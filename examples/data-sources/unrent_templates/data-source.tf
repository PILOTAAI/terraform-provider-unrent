data "unrent_templates" "analytics" {
  category = "analytics"
}

output "analytics_apps" {
  value = { for t in data.unrent_templates.analytics.templates : t.id => t.name }
}
