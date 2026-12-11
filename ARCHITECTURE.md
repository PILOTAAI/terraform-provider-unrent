# Provider architecture

[Open the interactive diagram](architecture/terraform-provider-unrent.html) · [Security audit](../docs/security-audit-2026-11-23.md)

![Terraform provider for Unrent architecture](architecture/terraform-provider-unrent.svg)

The provider is a local Terraform protocol 6 plugin that talks only to Unrent's typed public API. It does not reach the customer host directly and cannot approve held jobs.

## Authority and data flow

1. The root Terraform configuration selects the API origin, organisation and credential source. Precedence is explicit configuration, environment, GitHub Actions exchange, then the Unrent CLI credential file.
2. The provider calls `/me`, confirms the token's organisation, and gives resources a shared client with bounded responses, URL-escaped parameters, retry limits and generated operation metadata.
3. Write-only secrets are age-sealed locally to a server recipient before they enter the API. The control plane receives ciphertext and the customer agent opens it locally. Every such seal (variables, storage and off-site credentials, registry passwords, build secrets, a repository token, drain, secret-manager, tunnel, AI and Tailscale keys, basic auth passwords, a mesh's environment key wrapped to each member server) goes only to a key a server signed with the signing key the resource pinned for it on first use, in its private state (`internal/attest`, `agent_trust.go`, `docs/agent-keys.md` §8.1).
4. Destructive or policy-sensitive operations return an approval hold. The provider prints the exact approval page and polls; a separate human passkey assertion releases the job.
5. Ephemeral database credentials are created on the server, sealed to a one-time client-held age key and marked sensitive by the provider. Terraform backend and consumer security still matter.
6. Provider source is tested in the monorepo, synchronized to the standalone public repository, byte-compared at the public tag, then GPG-signed for Terraform/OpenTofu registry distribution.

## Security boundaries

- A token is bound to one organisation; CI tokens are short-lived and environment-bound.
- The provider is not an approval principal. A value in Terraform configuration cannot manufacture a WebAuthn approval.
- Sensitive schema flags reduce accidental display, but they do not make an insecure Terraform state backend safe.
- Root-module provider configuration is a trust boundary. Child modules should receive a configured provider and must not be allowed to choose an arbitrary API origin.
- API origins require HTTPS. Literal loopback HTTP is available only through the explicit development-only transport option and cannot be selected by normal provider configuration.
- GitHub Actions discovery accepts only secure absolute issuer and token endpoints; every exchange remains audience-, repository- and environment-bound by the control plane.
- Ephemeral PostgreSQL and MySQL connection material writes the returned CA to a private temporary file, enables hostname verification (`verify-full` / `VERIFY_IDENTITY`) and removes that file when the ephemeral resource closes.

## Module lifecycle

The Hetzner module keeps the cloud token write-only, creates an Unrent cloud connection, provisions through Unrent, and emits server identity and network data. Bootstrap tokens are short-lived and single-use; install/user-data outputs are sensitive. Resource ownership rules distinguish user-authored `unrent.toml` from provider-managed configuration and require explicit override before the provider replaces repository-owned settings.

The generated operation registry and OpenAPI contract tests are the drift boundary: new public operations, resources or approval semantics must update the contract and generated client together.
