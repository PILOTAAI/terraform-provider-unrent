# tofu test (scripts/terraform-modules.sh): the module's plan against a mock of the provider (no API, no account).
mock_provider "unrent" {}

variables {
  name = "staging"
}

run "an_environment_alone" {
  command = plan

  assert {
    condition     = unrent_environment.this.name == "staging" && unrent_environment.this.tier == "development"
    error_message = "the environment is not as configured"
  }
  assert {
    condition     = length(unrent_environment_protection.this) == 0 && length(unrent_variables.this) == 0
    error_message = "protection and variables are managed only when given"
  }
}

run "protected_with_variables" {
  command = plan

  variables {
    name      = "production"
    tier      = "production"
    approvals = 1
    protection = {
      branches = ["main"]
      images   = "approval"
      freeze   = [{ start_cron = "0 18 * * 5", end_cron = "0 6 * * 1", timezone = "Europe/Berlin" }]
    }
    variables       = { LOG_FORMAT = "json" }
    secrets         = { SENTRY_DSN = "https://never-in-state@example.com/1" }
    secrets_version = "1"
  }

  assert {
    condition     = unrent_environment_protection.this[0].environment == "production" && unrent_environment_protection.this[0].branches == tolist(["main"]) && unrent_environment_protection.this[0].images == "approval"
    error_message = "the protection is not as configured"
  }
  assert {
    condition     = length(unrent_environment_protection.this[0].freeze) == 1 && unrent_environment_protection.this[0].freeze[0].start_cron == "0 18 * * 5"
    error_message = "the freeze window is not as configured"
  }
  assert {
    condition     = unrent_variables.this[0].scope == "environment" && unrent_variables.this[0].environment == "production" && unrent_variables.this[0].variables["LOG_FORMAT"] == "json"
    error_message = "the environment's variables are not as configured"
  }
}

# Inputs the provider would refuse, or that would silently do nothing, fail at plan with the input named.
run "secrets_without_a_version_are_refused" {
  command = plan
  variables {
    secrets = { API_TOKEN = "never-in-state" }
  }
  expect_failures = [var.secrets]
}

run "an_invalid_name_is_refused" {
  command = plan
  variables {
    name = "Staging"
  }
  expect_failures = [var.name]
}

run "an_unknown_tier_is_refused" {
  command = plan
  variables {
    tier = "prod"
  }
  expect_failures = [var.tier]
}

run "approvals_out_of_range_are_refused" {
  command = plan
  variables {
    approvals = 3
  }
  expect_failures = [var.approvals]
}

run "an_invalid_project_id_is_refused" {
  command = plan
  variables {
    project_id = "shop"
  }
  expect_failures = [var.project_id]
}
