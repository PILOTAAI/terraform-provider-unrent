---
page_title: "unrent_domain_rules Resource - unrent"
subcategory: ""
description: |-
  The route rules of one `unrent_domain`: redirects, response headers, basic auth, forward auth, a rate limit, and whether it arrives directly or through the server's Cloudflare Tunnel.
---

# unrent_domain_rules (Resource)

The route rules of one `unrent_domain`: redirects, response headers, basic auth, forward auth, a rate limit, and whether it arrives directly or through the server's Cloudflare Tunnel. The rules are replaced whole on every change, so this resource owns all of them for its host (rules set in the console show as drift). The basic auth password is write-only: sealed on this machine to each server of the domain's service, never in the plan or the state. Destroying the resource removes every rule; the domain stays. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "staging_password" {
  type      = string
  sensitive = true
}

# Every rule of the host: a PUT replaces the whole set, so this resource owns them all.
resource "unrent_domain_rules" "shop" {
  host = unrent_domain.shop.host

  redirects = [
    { path = "/blog/*", to = "https://blog.example.com/", append_uri = true },
    { path = "/old-pricing", to = "/pricing", status = 301 },
  ]
  set_headers    = { "X-Frame-Options" = "DENY", "Strict-Transport-Security" = "max-age=31536000" }
  delete_headers = ["Server"]

  # Write-only (Terraform/OpenTofu >= 1.11): sealed here to each server of the service, never in the state.
  basic_auth_username    = "preview"
  basic_auth_password_wo = var.staging_password
  basic_auth_version     = "1" # change it to send a new password

  rate_limit = { requests = 100, window_seconds = 60, burst = 20 }
}

# www redirects everything to the apex (another domain of the same service).
resource "unrent_domain_rules" "www" {
  host        = "www.${unrent_domain.shop.host}"
  redirect_to = unrent_domain.shop.host
}
```

## Schema

### Required

- `host` (String) The domain (e.g. `unrent_domain.app.host`).

### Optional

- `basic_auth_password_wo` (String, Sensitive, Write-only: never stored in the plan or state) Write-only (Terraform/OpenTofu ≥ 1.11): sealed here to each server of the domain's service, sent with every change of the rules, never stored. Change `basic_auth_version` to send a new password.
- `basic_auth_username` (String) Ask for a username and password (`basic_auth_password_wo`) before anything else.
- `basic_auth_version` (String) Change it to send `basic_auth_password_wo` again (any other change sends it too).
- `delete_headers` (List[String]) Response headers to remove (at most 20).
- `forward_auth` (Attributes) Ask a service of the same environment first: a 2xx answer lets the request through.
  - `forward_auth.copy_headers` Headers of its answer copied into the request (at most 10).
  - `forward_auth.port` 
  - `forward_auth.service` 
  - `forward_auth.uri` The path it is asked on, e.g. `/api/verify`.
- `rate_limit` (Attributes) Per client address: `requests` per `window_seconds` on average, at most `burst` at once (then 429). Not through a tunnel; every server of the service must support it.
  - `rate_limit.burst` 
  - `rate_limit.requests` 
  - `rate_limit.window_seconds` 
- `redirect_to` (String) Redirect every request to another domain of the same service (e.g. `www` to the apex). A host that redirects everything has no other rules.
- `redirects` (Attributes) Redirects by path (at most 50), in order.
  - `redirects.append_uri` Append the rest of the request path (a prefix rule).
  - `redirects.path` An exact path, or a prefix ending in `*`.
  - `redirects.status` 
  - `redirects.to` A path or an http(s) URL.
- `set_headers` (Map[String]) Response headers to set (at most 20).
- `via` (String) `direct`, or `tunnel` through the server's Cloudflare Tunnel.

### Read-Only

- `basic_auth_sealed_for` (List[String]) The servers the password is sealed to (sorted). When the service's servers change, the plan shows this changing and the apply seals the password again.
- `id` (String)
- `servers` (List[String]) The servers of the domain's service (sorted): what the password is sealed to.

## Who owns each field

| Field | Owner |
|---|---|
| `basic_auth_password_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `basic_auth_sealed_for` | Unrent (read-only: set by the platform, shown in the console) |
| `basic_auth_username` | Terraform |
| `basic_auth_version` | Terraform |
| `delete_headers` | Terraform |
| `forward_auth` | Terraform |
| `host` | Terraform |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `rate_limit` | Terraform |
| `redirect_to` | Terraform |
| `redirects` | Terraform |
| `servers` | Unrent (read-only: set by the platform, shown in the console) |
| `set_headers` | Terraform |
| `via` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_domain_rules.example <host>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_domain_rules.example
  identity = {
    host = "…"
  }
}
```
