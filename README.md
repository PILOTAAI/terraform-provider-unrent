# terraform-provider-unrent

The [Unrent](https://unrent.dev) provider for [OpenTofu](https://opentofu.org) and Terraform: projects,
environments, services (from an image or a repository), variables with sealed secrets, schedules, databases and
their links, domains, storage targets, notification channels, the status page and project roles, managed through
Unrent's public API (`https://api.unrent.dev/v1`) only.

## Architecture

The [provider architecture](ARCHITECTURE.md) covers credential selection, GitHub Actions OIDC, API and tenant
authority, local age sealing, human approval holds, Terraform state and the monorepo-to-registry release chain. Open
the [interactive source-linked diagram](architecture/terraform-provider-unrent.html) for the full flow.

![Terraform provider for Unrent architecture](architecture/terraform-provider-unrent.svg)

```terraform
terraform {
  required_providers {
    unrent = { source = "pilotaai/unrent" }
  }
}
provider "unrent" {} # UNRENT_TOKEN: a personal token with the read, deploy and manage scopes
```

- **Passkeys are never bypassed.** Deleting a service or app volume, dropping a database, changing a storage target and any change
  in an environment with an approval floor wait for a person to approve the exact job with a passkey in the console.
  The provider waits up to `approval_timeout` (default 15 minutes; the job is listed under Approvals in the console)
  or fails with the approval page and the digest the passkey signs.
- **Secrets never reach the state.** Secret values are write-only attributes (`*_wo`, OpenTofu/Terraform 1.11+),
  sealed with [age](https://age-encryption.org) to the server's public key on your machine before they are sent; the
  API never returns them. Bump the matching `*_version` attribute to send new values.
- **Only to a key a server signed.** Every resource that seals a secret (`unrent_variables`, `unrent_service_variables`,
  `unrent_storage_target`, `unrent_mesh`'s environment key and the others that seal to a server) seals to the key
  Unrent's API names (an environment's key, a server's own) only once a server that holds it has signed it, with the
  signing key the resource pinned for that server on first use (in its private state). A changed server key is refused with both
  fingerprints until `accept_server_keys` lists the new one; a key no server signed (older agents) is refused unless
  `trust_unattested = true`, as the CLI's `--accept-server-key` and `--trust-unattested`.
- **GitHub Actions without a stored secret:** `github_actions { environment = "production" }` exchanges the job's
  OIDC token for a ten-minute token bound to that environment.
- **Provider-resilience operations:** Terraform actions `unrent_volume_backup` and `unrent_volume_drill` request and
  track volume jobs. OpenTofu uses the equivalent `unrent volumes backup` and `unrent volumes drill` commands.
  Follow the [provider recovery runbook](https://unrent.dev/docs/provider-recovery/) for service transfer, scratch
  restore, promotion and source-loss recovery.

Documentation: [docs/](docs/) (also on the registries). The source is developed in
[PILOTAAI/unrent](https://github.com/PILOTAAI/unrent) (`terraform-provider-unrent/`, `docs/terraform.md`) and copied
here for each release by PILOTAAI/unrent's `.github/workflows/provider-release.yml`; change it there.

License: [MIT](LICENSE).
