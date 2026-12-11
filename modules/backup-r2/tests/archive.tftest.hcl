mock_provider "cloudflare" {}
mock_provider "unrent" {}

variables {
  account_id   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  bucket_name  = "orders-archive-test"
  jurisdiction = "eu"
}

run "provision_private_archive_before_credentials" {
  command = plan

  assert {
    condition = (
      cloudflare_r2_bucket.archive.account_id == var.account_id &&
      cloudflare_r2_bucket.archive.name == var.bucket_name &&
      cloudflare_r2_bucket.archive.jurisdiction == "eu" &&
      cloudflare_r2_bucket.archive.storage_class == "Standard" &&
      output.endpoint == "https://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.eu.r2.cloudflarestorage.com" &&
      length(unrent_storage_target.archive) == 0
    )
    error_message = "A new archive must use the exact account and jurisdiction before installing storage credentials."
  }
}

run "install_two_independent_targets" {
  command = plan
  variables {
    server_ids = ["agt_aaaaaaaaaaaaaaaa", "agt_bbbbbbbbbbbbbbbb"]
    access_key_ids = {
      agt_aaaaaaaaaaaaaaaa = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
      agt_bbbbbbbbbbbbbbbb = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    }
    secret_access_keys = {
      agt_aaaaaaaaaaaaaaaa = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
      agt_bbbbbbbbbbbbbbbb = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    }
    credential_generations = { agt_bbbbbbbbbbbbbbbb = 2 }
  }

  assert {
    condition = toset(keys(unrent_storage_target.archive)) == toset(var.server_ids) && alltrue([
      for id, target in unrent_storage_target.archive : target.server_id == id && target.target_id == output.storage_id &&
      target.storage_provider == "r2" && target.bucket == var.bucket_name && target.endpoint == output.endpoint &&
      target.region == null && target.prefix == "unrent" && target.versioning == "disabled" &&
      target.force_path_style && target.credentials_version == tostring(lookup(var.credential_generations, id, 0))
    ])
    error_message = "Every tested archive target must retain its own credential generation and use the exact private archive namespace."
  }
}

run "use_the_default_endpoint_only_for_default_jurisdiction" {
  command = plan
  variables {
    jurisdiction = "default"
  }

  assert {
    condition     = output.endpoint == "https://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.r2.cloudflarestorage.com"
    error_message = "The default R2 endpoint omits a jurisdiction label."
  }
}

run "reject_unknown_jurisdiction" {
  command = plan
  variables {
    jurisdiction = "ng"
  }
  expect_failures = [var.jurisdiction]
}

run "reject_rotation_for_another_server" {
  command = plan
  variables {
    credential_generations = { agt_bbbbbbbbbbbbbbbb = 1 }
  }
  expect_failures = [var.credential_generations]
}
