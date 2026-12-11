---
page_title: "unrent_server_settings Resource - unrent"
subcategory: ""
description: |-
  One server's settings, as its page in the console sets them: the capability ceiling, isolation exceptions and the GPU switch, the Locked down profile (web public or through a Cloudflare Tunnel only; SSH off, from some networks or through Tailscale only), hardening, and TPM key protection.
---

# unrent_server_settings (Resource)

One server's settings, as its page in the console sets them: the capability ceiling, isolation exceptions and the GPU switch, the Locked down profile (web public or through a Cloudflare Tunnel only; SSH off, from some networks or through Tailscale only), hardening, and TPM key protection. **Raising the ceiling, the isolation exceptions, Tailscale and key protection are policy jobs**: the provider prints the approval page and waits for approvers' passkeys (verified by the agent itself); it never approves. The Tailscale auth key is write-only: sealed here to the server, never in the plan or the state. Hardening runs the reviewed-plan flow of the console: a check, then an apply of exactly that plan (bound to its digest); it runs again after an exposure change, since the host follows the profile through it. Each block is optional: a block left out is not managed, and destroying this resource changes nothing on the server. Needs an org admin. Agent self-updates are actions (`unrent server update`), not settings; when the platform rollout updates a server is `unrent_server_update_policy`. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "tailscale_auth_key" {
  type      = string
  sensitive = true
  ephemeral = true
}

# A server's settings, as its page in the console sets them. Raising the ceiling, the isolation exceptions,
# Tailscale and key protection are policy jobs: apply prints the approval page and waits for approvers' passkeys.
# Leave a block out to keep the server's own value; destroying this resource changes nothing on the server.
resource "unrent_server_settings" "web" {
  server_id = "agt_0123456789abcdefgh"
  mode      = "manage"

  isolation = {
    privileged_builder = false
    app_cloud_metadata = false
    gpu                = true
  }

  # Web only through a Cloudflare Tunnel, SSH only through your tailnet (the auth key is sealed to the server here).
  exposure = {
    web = "closed"
    ssh = "tailscale"
  }
  tailscale_auth_key_wo      = var.tailscale_auth_key
  tailscale_auth_key_version = "1"

  # The host follows the profile through hardening: a reviewed check, then the apply of that plan.
  hardening = {
    allow_ports = [8443]
  }

  key_protection = {
    boot_binding = "pcr7"
  }
}
```

## Schema

### Required

- `server_id` (String)

### Optional

- `exposure` (Attributes) The Locked down profile. The provider firewall of a server Unrent created follows at once; the host follows through hardening (set `hardening` too). `ssh = "tailscale"` joins the tailnet with `tailscale_auth_key_wo` (a policy job) and closes SSH everywhere else.
  - `exposure.ssh` `off`, `from` (only from `ssh_from`) or `tailscale` (only through your tailnet).
  - `exposure.ssh_from` With `ssh = "from"`: up to 10 IPv4 or IPv6 addresses or networks, in canonical form (e.g. `198.51.100.7/32`).
  - `exposure.web` `on_demand` (80/443 open only while a service needs them), `public` (80/443 always open) or `closed` (reached only through a Cloudflare Tunnel).
- `hardening` (Attributes) Harden the host (firewall, SSH, unattended upgrades, Docker, swap, time, journald): a reviewed check, then the apply of that plan. Needs the server in manage mode. Read back from the last successful apply; checks that fail again on the server (drift) make the next plan apply it again.
  - `hardening.allow_ports` Extra firewall ports to keep open besides 22, 80 and 443 (up to 32; `[]` for none).
- `isolation` (Attributes) The server's isolation exceptions, signed together in one policy job (`policy.isolation.set`). The agent must report them (else update it first).
  - `isolation.app_cloud_metadata` App containers may reach the cloud's metadata service (blocked by default).
  - `isolation.gpu` GPU access for app containers (the GPU switch). Unset: kept as it is.
  - `isolation.privileged_builder` Builds on this server run in a privileged builder (needed by some Dockerfiles; weakens isolation).
- `key_protection` (Attributes) Keep the server's identity keys in its TPM 2.0 (a policy job, `policy.keys.protect`). Keys never move back to software from here.
  - `key_protection.boot_binding` `none`, or `pcr7` to seal them to the Secure Boot state too.
- `mode` (String) The capability ceiling: `observe`, `protect` or `manage`. Raising it is a policy job (passkeys); lowering it is only possible on the server itself (`sudo unrent policy lower observe|protect`), so a lower value is refused at plan time.
- `tailscale_auth_key_version` (String) Change it to join the tailnet again with a new `tailscale_auth_key_wo`.
- `tailscale_auth_key_wo` (String, Sensitive, Write-only: never stored in the plan or state) A Tailscale auth key (write-only, Terraform/OpenTofu ≥ 1.11), for `exposure.ssh = "tailscale"`: sealed here to the server, never stored. Sent when the server joins the tailnet or `tailscale_auth_key_version` changes.

### Read-Only

- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `exposure` | Terraform |
| `hardening` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `isolation` | Terraform |
| `key_protection` | Terraform |
| `mode` | Terraform when set; left as it is (the console's or the default) when not |
| `server_id` | Terraform |
| `tailscale_auth_key_version` | Terraform |
| `tailscale_auth_key_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- **Raising the ceiling, the isolation exceptions, Tailscale and key protection are policy jobs**: the provider prints the approval page and waits for approvers' passkeys (verified by the agent itself); it never approves.
- `exposure`: `ssh = "tailscale"` joins the tailnet with `tailscale_auth_key_wo` (a policy job) and closes SSH everywhere else.
- `isolation`: The server's isolation exceptions, signed together in one policy job (`policy.isolation.set`).
- `key_protection`: Keep the server's identity keys in its TPM 2.0 (a policy job, `policy.keys.protect`).
- `mode`: Raising it is a policy job (passkeys); lowering it is only possible on the server itself (`sudo unrent policy lower observe|protect`), so a lower value is refused at plan time.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_server_settings.example <server_id>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_server_settings.example
  identity = {
    server_id = "…"
  }
}
```
