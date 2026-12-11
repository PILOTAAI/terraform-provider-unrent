output "name" {
  description = "The environment's name (what services, databases and domains name as their environment)."
  value       = unrent_environment.this.name
}

output "network" {
  description = "The environment's Docker network on its servers."
  value       = unrent_environment.this.network
}

output "protected" {
  description = "Whether deploy protection is in force."
  value       = unrent_environment.this.protected
}
