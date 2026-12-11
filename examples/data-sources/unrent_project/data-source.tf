# By name (or by id = "prj_…").
data "unrent_project" "shop" {
  name = "shop"
}

output "shop_environments" {
  value = data.unrent_project.shop.environments
}
