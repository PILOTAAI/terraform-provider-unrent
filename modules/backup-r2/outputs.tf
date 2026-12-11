output "storage_id" {
  description = "Storage target alias on all enrolled servers."
  value       = local.target_id
}

output "endpoint" {
  description = "The S3 endpoint for the exact Cloudflare account and bucket jurisdiction."
  value       = local.endpoint
}
