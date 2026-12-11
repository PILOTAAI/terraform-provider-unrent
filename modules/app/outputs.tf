output "service_id" {
  description = "The service's id (<environment>/<name>)."
  value       = unrent_service.this.id
}

output "service_name" {
  description = "The service's name."
  value       = unrent_service.this.name
}

output "domain_records" {
  description = "For each domain, the DNS records to create at your DNS provider (ownership TXT, then A/AAAA or CNAME)."
  value       = { for host, d in unrent_domain.this : host => d.records }
}

output "database_name" {
  description = "The linked database's name, or null."
  value       = one(unrent_database.this[*].name)
}

output "database_variables" {
  description = "The names of the variables the database link set on the service (DATABASE_URL, …)."
  value       = one(unrent_database_link.this[*].names)
}
