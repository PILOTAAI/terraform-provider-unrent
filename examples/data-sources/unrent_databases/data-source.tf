data "unrent_databases" "all" {}

output "databases_backed_up_on_the_server_only" {
  value = [for d in data.unrent_databases.all.databases : d.id if !d.offsite]
}
