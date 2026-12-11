output "observed_size_gb" {
  description = "Provider capacity of the verified data volume. The guest filesystem and database capacity are verified separately."
  value       = try(one(data.hcloud_volumes.database.volumes[*].size), null)
}
