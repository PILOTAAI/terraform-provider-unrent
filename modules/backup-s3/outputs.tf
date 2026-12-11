output "storage_id" {
  description = "Common Unrent storage target ID after each server approves and tests it."
  value       = local.target_id
  depends_on  = [unrent_storage_target.archive]
}
