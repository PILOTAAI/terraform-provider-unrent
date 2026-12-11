# Unrent app module

One app on [Unrent](https://unrent.dev) for OpenTofu and Terraform: an `unrent_service` (from an image or a
repository), one `unrent_domain` per host, its `unrent_service_variables` (secrets as an ephemeral, write-only input,
never in the plan or the state) and, optionally, an `unrent_database` linked to it.

```terraform
module "shop" {
  source  = "pilotaai/app/unrent"
  version = "~> 0.1"

  environment = "production"
  name        = "shop"
  server_id   = data.unrent_servers.all.servers[0].id
  image       = "ghcr.io/acme/shop:1.4.2"
  port        = 8080
  domains     = ["shop.example.com"]

  secrets         = { STRIPE_KEY = var.stripe_key } # an ephemeral, sensitive variable
  secrets_version = "2026-11-21"                    # change it to send the secrets again
  database        = { version = "17" }
}
```

Needs OpenTofu or Terraform 1.11 or later and the `pilotaai/unrent` provider 0.2.0 or later (`replicas`, `references`). Every approval the console asks for is
still asked for: deleting the service or dropping the database waits for an approver's passkey, and the provider
prints the page and waits; it never approves.

- Inputs: `variables.tf`. Outputs: `outputs.tf` (`service_id`, `service_name`, `domain_records`, `database_name`,
  `database_variables`).
- Example: [`examples/basic`](examples/basic). Tests: `tofu test` (plans against a mock provider; no account needed).
- Developed in [PILOTAAI/unrent](https://github.com/PILOTAAI/unrent) (`terraform-provider-unrent/modules/app/`); this
  repository is published from there for each release, so open issues and changes there.

License: [MIT](LICENSE).
