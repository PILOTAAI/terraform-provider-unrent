# tofu test (scripts/terraform-modules.sh): the module's plan against a mock of the provider (no API, no account).
mock_provider "unrent" {}

# The ids the API would answer, in the shapes the provider checks (a mock's own random strings are not).
override_resource {
  target = unrent_cloud_connection.this
  values = { id = "pcn_aaaaaaaaaaaaaaaaaaaa" }
}

override_resource {
  target = unrent_server.this
  values = { id = "psv_0123456789abcdef0123", agent_id = "agt_0123456789abcdefgh" }
}

variables {
  name    = "web-1"
  api_key = "never-in-state-0123456789abcdefghijklmnopqrstuv"
}

run "a_connection_and_a_server" {
  command = plan

  assert {
    condition     = length(unrent_cloud_connection.this) == 1 && unrent_cloud_connection.this[0].cloud == "hetzner" && unrent_cloud_connection.this[0].name == "Hetzner" && unrent_cloud_connection.this[0].api_key_version == "1"
    error_message = "one Hetzner connection, created from the key"
  }
  assert {
    condition     = unrent_server.this.name == "web-1" && unrent_server.this.location == "fsn1" && unrent_server.this.server_type == "cx23" && unrent_server.this.image == "ubuntu-24.04"
    error_message = "the server is not as configured"
  }
  assert {
    condition     = unrent_server.this.ssh == "off" && unrent_server.this.web == "public"
    error_message = "the server boots Locked down: SSH off, the web open"
  }
  assert {
    condition     = length(unrent_server_settings.this) == 0
    error_message = "settings are managed only when given"
  }
}

run "an_existing_connection" {
  command = plan

  variables {
    connection_id = "pcn_0123456789abcdef0123"
    api_key       = null
    location      = "nbg1"
    server_type   = "cx33"
  }

  assert {
    condition     = length(unrent_cloud_connection.this) == 0
    error_message = "no connection is created when one is given"
  }
  assert {
    condition     = unrent_server.this.connection_id == "pcn_0123456789abcdef0123" && output.connection_id == "pcn_0123456789abcdef0123"
    error_message = "the server is not created through the given connection"
  }
  assert {
    condition     = unrent_server.this.location == "nbg1" && unrent_server.this.server_type == "cx33"
    error_message = "the location and type are not the ones given"
  }
}

run "ssh_from_an_address" {
  command = plan

  variables {
    ssh            = "from"
    ssh_from       = ["198.51.100.7/32"]
    ssh_public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleExample you@laptop"
  }

  assert {
    condition     = unrent_server.this.ssh == "from" && unrent_server.this.ssh_from == tolist(["198.51.100.7/32"]) && unrent_server.this.ssh_public_key != null
    error_message = "SSH is not open only to the address given"
  }
}

run "with_settings" {
  command = plan

  variables {
    settings = {
      mode           = "manage"
      isolation      = { privileged_builder = false, app_cloud_metadata = false, gpu = true }
      exposure       = { web = "closed", ssh = "tailscale" }
      hardening      = { allow_ports = [8443] }
      key_protection = { boot_binding = "pcr7" }
    }
    tailscale_auth_key         = "tskey-auth-never-in-state"
    tailscale_auth_key_version = "1"
  }

  assert {
    # Terraform keeps the upstream computed agent_id unknown during a plan; OpenTofu currently applies the override
    # earlier. Assert the engine-independent settings shape here; main.tf wires server_id directly to agent_id.
    condition     = length(unrent_server_settings.this) == 1 && unrent_server_settings.this[0].mode == "manage"
    error_message = "the settings are not managed"
  }
  assert {
    condition     = unrent_server_settings.this[0].exposure.web == "closed" && unrent_server_settings.this[0].exposure.ssh == "tailscale" && unrent_server_settings.this[0].tailscale_auth_key_version == "1"
    error_message = "the exposure is not as configured"
  }
  assert {
    condition     = unrent_server_settings.this[0].isolation.gpu && !unrent_server_settings.this[0].isolation.privileged_builder && unrent_server_settings.this[0].hardening.allow_ports == toset([8443]) && unrent_server_settings.this[0].key_protection.boot_binding == "pcr7"
    error_message = "isolation, hardening or key protection are not as configured"
  }
}

run "settings_left_out_are_not_managed" {
  command = plan

  variables {
    settings = { exposure = { web = "public", ssh = "off" } }
  }

  assert {
    condition     = unrent_server_settings.this[0].isolation == null && unrent_server_settings.this[0].hardening == null && unrent_server_settings.this[0].key_protection == null
    error_message = "a block left out must stay unmanaged"
  }
}

# Inputs the provider would refuse fail at plan with the input named.
run "no_connection_and_no_api_key_is_refused" {
  command = plan
  variables {
    api_key = null
  }
  expect_failures = [var.api_key]
}

run "an_invalid_name_is_refused" {
  command = plan
  variables {
    name = "Web_1"
  }
  expect_failures = [var.name]
}

run "an_invalid_connection_id_is_refused" {
  command = plan
  variables {
    connection_id = "hetzner"
  }
  expect_failures = [var.connection_id]
}

run "an_unknown_ssh_mode_is_refused" {
  command = plan
  variables {
    ssh = "on"
  }
  expect_failures = [var.ssh]
}

run "ssh_from_without_a_key_is_refused" {
  command = plan
  variables {
    ssh      = "from"
    ssh_from = ["198.51.100.7/32"]
  }
  expect_failures = [var.ssh]
}

run "ssh_from_addresses_without_ssh_from_are_refused" {
  command = plan
  variables {
    ssh_from = ["198.51.100.7/32"]
  }
  expect_failures = [var.ssh_from]
}

run "an_unknown_web_mode_is_refused" {
  command = plan
  variables {
    web = "open"
  }
  expect_failures = [var.web]
}
