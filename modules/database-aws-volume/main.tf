data "aws_instance" "host" {
  region      = var.region
  instance_id = var.instance_id
}

data "aws_ebs_volumes" "existing" {
  region = var.region
  tags = {
    "unrent:database-volume" = local.volume_identity
  }
}

data "aws_ebs_volume" "existing" {
  count  = length(data.aws_ebs_volumes.existing.ids) == 1 ? 1 : 0
  region = var.region

  filter {
    name   = "volume-id"
    values = data.aws_ebs_volumes.existing.ids
  }
}

locals {
  volume_identity = "${var.instance_id}:${var.device_name}"
  existing        = one(data.aws_ebs_volume.existing)
  attachments     = [for disk in data.aws_instance.host.ebs_block_device : disk if disk.device_name == var.device_name]
}

resource "aws_ebs_volume" "data" {
  region            = var.region
  availability_zone = data.aws_instance.host.availability_zone
  encrypted         = true
  type              = "gp3"
  size              = var.size_gib
  final_snapshot    = true

  tags = merge({
    "unrent:database-volume" = local.volume_identity
    }, var.database_growth_ref == null ? {} : {
    "unrent:database-volume-growth" = var.database_growth_ref
  })

  lifecycle {
    prevent_destroy = true

    precondition {
      condition     = data.aws_instance.host.availability_zone == var.availability_zone
      error_message = "The selected database host does not match the approved availability zone."
    }

    precondition {
      condition = alltrue([
        for disk in data.aws_instance.host.root_block_device : disk.device_name != var.device_name
        ]) && (var.expected_volume_id == null ? length(local.attachments) == 0 : length(local.attachments) == 1 &&
      alltrue([for disk in local.attachments : disk.volume_id == var.expected_volume_id && !disk.delete_on_termination]))
      error_message = "The requested device must be a free data slot or contain the exact existing volume with deletion on termination disabled."
    }

    precondition {
      condition     = length(data.aws_ebs_volumes.existing.ids) <= 1
      error_message = "More than one volume matches the database attachment identity."
    }

    precondition {
      condition = local.existing == null ? var.expected_volume_id == null : (
        local.existing.id == var.expected_volume_id &&
        local.existing.availability_zone == var.availability_zone &&
        local.existing.encrypted && local.existing.volume_type == "gp3" &&
        var.size_gib >= local.existing.size
      )
      error_message = "Supply the existing volume ID and request a size at least as large as the encrypted gp3 volume in the approved zone."
    }

    postcondition {
      condition     = var.expected_volume_id == null || self.id == var.expected_volume_id
      error_message = "The managed volume does not match the approved volume ID."
    }
  }
}

resource "aws_volume_attachment" "data" {
  region       = var.region
  device_name  = var.device_name
  instance_id  = data.aws_instance.host.id
  volume_id    = aws_ebs_volume.data.id
  force_detach = false
  skip_destroy = true

  lifecycle {
    prevent_destroy = true
  }
}
