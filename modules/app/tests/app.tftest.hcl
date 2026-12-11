# tofu test (scripts/terraform-modules.sh): the module's plan against a mock of the provider (no API, no account).
mock_provider "unrent" {}

variables {
  environment = "production"
  name        = "shop-web"
  server_id   = "agt_0123456789abcdefgh"
  image       = "ghcr.io/acme/shop:1.4.2"
  port        = 8080
}

run "a_service_alone" {
  command = plan

  assert {
    condition     = unrent_service.this.name == "shop-web" && unrent_service.this.environment == "production" && unrent_service.this.port == 8080
    error_message = "the service is not as configured"
  }
  assert {
    condition     = length(unrent_domain.this) == 0 && length(unrent_service_variables.this) == 0 && length(unrent_database.this) == 0 && length(unrent_database_link.this) == 0
    error_message = "nothing but the service should be planned"
  }
}

run "domains_variables_and_a_database" {
  command = plan

  variables {
    domains         = ["shop.example.com", "www.shop.example.com"]
    variables       = { LOG_LEVEL = "info" }
    secrets         = { STRIPE_KEY = "sk_test_never_in_state" }
    secrets_version = "1"
    database        = { version = "17" }
  }

  assert {
    condition     = toset(keys(unrent_domain.this)) == toset(["shop.example.com", "www.shop.example.com"])
    error_message = "one unrent_domain per host"
  }
  assert {
    condition     = unrent_service_variables.this[0].variables["LOG_LEVEL"] == "info" && unrent_service_variables.this[0].secrets_version == "1"
    error_message = "the variables are not as configured"
  }
  assert {
    # The default database name is the service's, with underscores (database names take no hyphen).
    condition     = unrent_database.this[0].name == "shop_web" && unrent_database.this[0].engine == "postgres" && unrent_database.this[0].server_id == "agt_0123456789abcdefgh"
    error_message = "the database is not as configured"
  }
  assert {
    condition     = unrent_database_link.this[0].service == "shop-web" && unrent_database_link.this[0].apply
    error_message = "the database is not linked to the service"
  }
}

run "an_explicit_database_name" {
  command = plan

  variables {
    database = { name = "orders", engine = "postgres" }
  }

  assert {
    condition     = unrent_database.this[0].name == "orders"
    error_message = "the database name is not the one given"
  }
}

# Inputs the provider would refuse, or that would silently do nothing, fail at plan with the input named.
run "secrets_without_a_version_are_refused" {
  command = plan
  variables {
    secrets = { STRIPE_KEY = "sk_test_never_in_state" }
  }
  expect_failures = [var.secrets]
}

run "an_invalid_name_is_refused" {
  command = plan
  variables {
    name = "Shop_Web"
  }
  expect_failures = [var.name]
}

run "an_invalid_environment_is_refused" {
  command = plan
  variables {
    environment = "-prod"
  }
  expect_failures = [var.environment]
}

run "an_invalid_server_id_is_refused" {
  command = plan
  variables {
    server_id = "web-1"
  }
  expect_failures = [var.server_id]
}

run "a_port_out_of_range_is_refused" {
  command = plan
  variables {
    port = 70000
  }
  expect_failures = [var.port]
}

run "image_and_repository_together_are_refused" {
  command = plan
  variables {
    repository = { type = "github", installation_id = 1, repo_id = 2, branch = "main" }
  }
  expect_failures = [var.image]
}

run "replicas_out_of_range_are_refused" {
  command = plan
  variables {
    replicas = 0
  }
  expect_failures = [var.replicas]
}

run "an_invalid_domain_is_refused" {
  command = plan
  variables {
    domains = ["Shop.Example.com"]
  }
  expect_failures = [var.domains]
}

run "an_unknown_database_engine_is_refused" {
  command = plan
  variables {
    database = { engine = "oracle" }
  }
  expect_failures = [var.database]
}
