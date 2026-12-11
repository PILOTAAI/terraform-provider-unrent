mock_provider "hcloud" {}

variables {
  binding = {
    volume_id  = "2705"
    server_id  = "91"
    env        = "production"
    database   = "orders"
    location   = "fsn1"
    minimum_gb = 100
  }
}

override_data {
  target = data.hcloud_volumes.database
  values = {
    volumes = [{
      id                = 2705
      name              = "orders-data"
      server_id         = 91
      location          = "fsn1"
      size              = 100
      delete_protection = true
      linux_device      = "/dev/disk/by-id/scsi-0HC_Volume_2705"
      labels = {
        unrent-database-environment = "production"
        unrent-database-name        = "orders"
        unrent-database-member      = "91"
      }
    }]
  }
}

run "observes_the_reviewed_volume" {
  command = apply
  assert {
    condition     = output.observed_size_gb == 100
    error_message = "The reader must return the capacity of the exact attached provider volume."
  }
}

run "refuses_unapplied_capacity" {
  command = plan
  variables {
    binding = {
      volume_id  = "2705"
      server_id  = "91"
      env        = "production"
      database   = "orders"
      location   = "fsn1"
      minimum_gb = 101
    }
  }
  expect_failures = [data.hcloud_volumes.database]
}

run "refuses_attachment_drift" {
  command = plan
  variables {
    binding = {
      volume_id  = "2705"
      server_id  = "92"
      env        = "production"
      database   = "orders"
      location   = "fsn1"
      minimum_gb = 100
    }
  }
  expect_failures = [data.hcloud_volumes.database]
}
