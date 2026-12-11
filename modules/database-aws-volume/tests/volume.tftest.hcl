mock_provider "aws" {
  mock_resource "aws_ebs_volume" {
    defaults = {
      id = "vol-0123456789abcdef0"
    }
  }
  mock_data "aws_instance" {
    defaults = {
      id                = "i-0123456789abcdef0"
      availability_zone = "eu-west-1a"
      root_block_device = []
      ebs_block_device  = []
    }
  }
  mock_data "aws_ebs_volumes" {
    defaults = {
      ids = []
    }
  }
}

variables {
  region             = "eu-west-1"
  availability_zone  = "eu-west-1a"
  instance_id        = "i-0123456789abcdef0"
  size_gib           = 64
  expected_volume_id = null
}

run "creates_dedicated_encrypted_volume" {
  command = plan

  assert {
    condition = (
      aws_ebs_volume.data.encrypted && aws_ebs_volume.data.final_snapshot &&
      aws_ebs_volume.data.size == 64 && aws_ebs_volume.data.type == "gp3" &&
      aws_volume_attachment.data.device_name == "/dev/sdf" &&
      !contains(keys(aws_ebs_volume.data.tags), "unrent:database-volume-growth") &&
      !aws_volume_attachment.data.force_detach && aws_volume_attachment.data.skip_destroy
    )
    error_message = "The database disk and attachment defaults are unsafe."
  }
}

run "opts_in_only_for_the_declared_database" {
  command = plan
  variables {
    database_growth_ref = "production/orders"
  }
  assert {
    condition     = aws_ebs_volume.data.tags["unrent:database-volume-growth"] == "production/orders"
    error_message = "Native growth must be expressly bound to the declared database."
  }
}

run "rejects_mismatched_zone" {
  command = plan
  variables {
    availability_zone = "eu-west-1b"
  }
  expect_failures = [aws_ebs_volume.data]
}

run "rejects_root_attachment" {
  command = plan
  variables {
    device_name = "/dev/sda"
  }
  expect_failures = [var.device_name]
}

run "rejects_missing_existing_volume" {
  command = plan
  variables {
    expected_volume_id = "vol-0123456789abcdef0"
  }
  expect_failures = [aws_ebs_volume.data]
}

run "grows_existing_encrypted_volume" {
  command = plan
  variables {
    size_gib           = 128
    expected_volume_id = "vol-0123456789abcdef0"
  }
  override_data {
    target = data.aws_instance.host
    values = {
      id                = "i-0123456789abcdef0"
      availability_zone = "eu-west-1a"
      root_block_device = []
      ebs_block_device = [{
        device_name           = "/dev/sdf"
        volume_id             = "vol-0123456789abcdef0"
        delete_on_termination = false
        encrypted             = true
        volume_type           = "gp3"
        volume_size           = 64
        iops                  = 3000
        throughput            = 125
        kms_key_id            = "fixture"
        snapshot_id           = ""
        tags                  = {}
      }]
    }
  }
  override_data {
    target = data.aws_ebs_volumes.existing
    values = { ids = ["vol-0123456789abcdef0"] }
  }
  override_data {
    target = data.aws_ebs_volume.existing
    values = {
      id                = "vol-0123456789abcdef0"
      availability_zone = "eu-west-1a"
      encrypted         = true
      volume_type       = "gp3"
      size              = 64
    }
  }
  assert {
    condition     = aws_ebs_volume.data.size == 128 && aws_volume_attachment.data.instance_id == "i-0123456789abcdef0"
    error_message = "The provider volume did not plan growth."
  }
}

run "rejects_shrink" {
  command = plan
  variables {
    size_gib           = 32
    expected_volume_id = "vol-0123456789abcdef0"
  }
  override_data {
    target = data.aws_instance.host
    values = {
      id                = "i-0123456789abcdef0"
      availability_zone = "eu-west-1a"
      root_block_device = []
      ebs_block_device = [{
        device_name           = "/dev/sdf"
        volume_id             = "vol-0123456789abcdef0"
        delete_on_termination = false
        encrypted             = true
        volume_type           = "gp3"
        volume_size           = 64
        iops                  = 3000
        throughput            = 125
        kms_key_id            = "fixture"
        snapshot_id           = ""
        tags                  = {}
      }]
    }
  }
  override_data {
    target = data.aws_ebs_volumes.existing
    values = { ids = ["vol-0123456789abcdef0"] }
  }
  override_data {
    target = data.aws_ebs_volume.existing
    values = {
      id                = "vol-0123456789abcdef0"
      availability_zone = "eu-west-1a"
      encrypted         = true
      volume_type       = "gp3"
      size              = 64
    }
  }
  expect_failures = [aws_ebs_volume.data]
}
