output "volume_id" {
  description = "Use this ID to identify the same EBS disk in the guest and in future plans."
  value       = aws_ebs_volume.data.id
}

output "capacity_gib" {
  description = "Provider volume capacity in GiB."
  value       = aws_ebs_volume.data.size
}

output "attachment" {
  description = "EC2 instance and device name for this volume."
  value = {
    instance_id = aws_volume_attachment.data.instance_id
    device_name = aws_volume_attachment.data.device_name
  }
}
