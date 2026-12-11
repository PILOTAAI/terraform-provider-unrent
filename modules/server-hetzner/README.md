# Unrent Hetzner server module

One Hetzner Cloud server that [Unrent](https://unrent.dev) creates and enrols, for OpenTofu and Terraform: an
`unrent_cloud_connection` to Hetzner from an ephemeral, write-only `api_key` (or an existing `connection_id`), an
`unrent_server` (its monthly price is in the plan) and, optionally, its `unrent_server_settings` with an ephemeral
Tailscale auth key. Neither key is ever in the plan or the state.

```terraform
module "web1" {
  source  = "pilotaai/server-hetzner/unrent"
  version = "~> 0.1"

  name        = "web-1"
  api_key     = var.hcloud_api_key # an ephemeral, sensitive variable
  location    = "fsn1"
  server_type = "cx23"
}
```

Needs OpenTofu or Terraform 1.11 or later and the `pilotaai/unrent` provider. Every approval the console asks for is
still asked for: deleting the server waits for an approver's passkey, and raising the ceiling, isolation exceptions,
Tailscale and key protection are policy jobs approvers sign; the provider prints the page and waits, it never
approves.

- Inputs: `variables.tf`. Outputs: `outputs.tf` (`connection_id`, `server_id`, `id`, `ipv4`, `ipv6`,
  `monthly_price`).
- Example: [`examples/basic`](examples/basic). Tests: `tofu test` (plans against a mock provider; no account needed).
- Developed in [PILOTAAI/unrent](https://github.com/PILOTAAI/unrent)
  (`terraform-provider-unrent/modules/server-hetzner/`); this repository is published from there for each release, so
  open issues and changes there.

License: [MIT](LICENSE).
