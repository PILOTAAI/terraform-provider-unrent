data "unrent_database_replica" "orders" {
  environment = "production"
  database    = "orders"
}

output "orders_writer" {
  value = jsondecode(data.unrent_database_replica.orders.result_json).primary_agent
}
