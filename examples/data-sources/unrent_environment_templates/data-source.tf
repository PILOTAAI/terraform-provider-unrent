data "unrent_environment_templates" "shop" {
  project_id = unrent_project.shop.id
}

output "shop_template_ids" {
  value = { for t in data.unrent_environment_templates.shop.templates : t.name => t.id }
}
