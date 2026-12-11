data "hcloud_volumes" "database" {
  with_selector = join(",", [
    "unrent-database-environment==${var.binding.env}",
    "unrent-database-name==${var.binding.database}",
    "unrent-database-member==${var.binding.server_id}",
  ])

  lifecycle {
    postcondition {
      condition = try(length(self.volumes) == 1 && alltrue([for volume in self.volumes :
        tostring(volume.id) == var.binding.volume_id &&
        tostring(volume.server_id) == var.binding.server_id &&
        volume.location == var.binding.location &&
        volume.delete_protection &&
        volume.linux_device == "/dev/disk/by-id/scsi-0HC_Volume_${var.binding.volume_id}" &&
        lookup(volume.labels, "unrent-database-environment", "") == var.binding.env &&
        lookup(volume.labels, "unrent-database-name", "") == var.binding.database &&
        lookup(volume.labels, "unrent-database-member", "") == var.binding.server_id &&
        volume.size >= var.binding.minimum_gb
      ]), false)
      error_message = "The reviewed volume identity, protection, placement, attachment or expected capacity did not match Hetzner's readback."
    }
  }
}
