# terraform query (Terraform 1.14 or later; OpenTofu: unrent export). Every environment's databases.
list "unrent_database" "all" {
  provider = unrent
}
