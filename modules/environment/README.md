# Unrent environment module

One environment on [Unrent](https://unrent.dev) for OpenTofu and Terraform: an `unrent_environment`, optionally its
`unrent_environment_protection` (approvals and freeze windows) and its `unrent_variables` layer (secrets as an
ephemeral, write-only input, never in the plan or the state).

```terraform
module "staging" {
  source  = "pilotaai/environment/unrent"
  version = "~> 0.1"

  name = "staging"
  tier = "staging"

  variables       = { LOG_LEVEL = "debug" }
  secrets         = { SENTRY_DSN = var.sentry_dsn } # an ephemeral, sensitive variable
  secrets_version = "2026-11-21"                    # change it to send the secrets again
}
```

Needs OpenTofu or Terraform 1.11 or later and the `pilotaai/unrent` provider 0.2.0 or later (`references`). Approvals stay where the console has
them: a production tier waits for an admin's passkey, and the approval floor and protection are policy jobs approvers
sign; the provider prints the page and waits, it never approves.

- Inputs: `variables.tf`. Outputs: `outputs.tf` (`name`, `network`, `protected`).
- Example: [`examples/basic`](examples/basic). Tests: `tofu test` (plans against a mock provider; no account needed).
- Developed in [PILOTAAI/unrent](https://github.com/PILOTAAI/unrent) (`terraform-provider-unrent/modules/environment/`);
  this repository is published from there for each release, so open issues and changes there.

License: [MIT](LICENSE).
