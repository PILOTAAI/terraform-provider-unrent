---
page_title: "unrent_byok_signer Resource - unrent"
subcategory: ""
description: |-
  The organisation's own job-signing key (BYOK, one per organisation): after the switch every server accepts only jobs your signer signed, so neither Unrent nor a compromised control plane can have a job run without it.
---

# unrent_byok_signer (Resource)

The organisation's own job-signing key (BYOK, one per organisation): after the switch every server accepts only jobs your signer signed, so neither Unrent nor a compromised control plane can have a job run without it. The signer (`tools/unrent-signer`) runs on your side and keeps the private key; this resource registers only its address and the key's id and **public** key (what `unrent-signer keygen` prints) and never handles a private key. With `active = true` (the default) the signer must prove it holds the key (put `client_key` in its `control_plane_keys` first: apply with `active = false` to read it), then every server gets a `policy.jobkey.set` job held for approver passkeys, which the provider waits for and never approves. A new `key_id` rotates to it (the old key signs the switch and is retired). `active = false`, or destroying an active signer, goes back to Unrent's key (`policy.jobkey.clear` per server, signed by your signer, with passkeys) and retires the key; a retired key cannot be activated again. Recovering a lost key stays in the console. Needs an owner.

## Example Usage

```terraform
# The organisation's own job-signing key. On a machine you control: `unrent-signer keygen --key acme-1.key` prints the
# key id and PUBLIC key (the private key never leaves that machine). Apply once with active = false, put client_key in
# the signer's control_plane_keys, start the signer, then set active = true: every server switches with a passkey.
resource "unrent_byok_signer" "this" {
  url        = "https://signer.acme.example"
  key_id     = "acme-1"
  public_key = "dGhpcy1pcy1hLXB1YmxpYy1rZXktZXhhbXBsZS0wMDA"
  active     = true
}

output "unrent_signer_control_plane_key" {
  value = unrent_byok_signer.this.client_key
}
```

## Schema

### Required

- `key_id` (String) The key's id, as in the signer's `keys` (e.g. `acme-1`). A new id rotates every server to the new key.
- `public_key` (String) The key's base64url Ed25519 **public** key, as `unrent-signer keygen` prints it. Never the private key (a PEM file): it stays with the signer.
- `url` (String) The signer: `https://…` on port 443 with a public DNS name (put it behind your TLS proxy).

### Optional

- `active` (Bool) Whether every server should verify jobs under this key (default true). False registers it only (to read `client_key` first), or leaves BYOK when it was active.

### Read-Only

- `client_fingerprint` (String) Its fingerprint, to compare with the signer's.
- `client_key` (String) The control plane's request key (public): put it in the signer's `control_plane_keys`.
- `fingerprint` (String) The key's fingerprint: compare it with `unrent-signer serve` and `sudo unrent status` (`job_signing`) on a server.
- `id` (String) `<org>/byok`: one per organisation (stays the same across rotations).
- `key_status` (String) registered, active, retired or lost.
- `servers_behind` (Set[String]) Servers (`agt_…`) not on the key the organisation wants yet (a switch waiting for a passkey, or an agent too old for BYOK).
- `signer_status` (String) untested, ok, unreachable or invalid (jobs fail closed while the signer cannot sign).

## Who owns each field

| Field | Owner |
|---|---|
| `active` | Terraform when set; left as it is (the console's or the default) when not |
| `client_fingerprint` | Unrent (read-only: set by the platform, shown in the console) |
| `client_key` | Unrent (read-only: set by the platform, shown in the console) |
| `fingerprint` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `key_id` | Terraform |
| `key_status` | Unrent (read-only: set by the platform, shown in the console) |
| `public_key` | Terraform |
| `servers_behind` | Unrent (read-only: set by the platform, shown in the console) |
| `signer_status` | Unrent (read-only: set by the platform, shown in the console) |
| `url` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- With `active = true` (the default) the signer must prove it holds the key (put `client_key` in its `control_plane_keys` first: apply with `active = false` to read it), then every server gets a `policy.jobkey.set` job held for approver passkeys, which the provider waits for and never approves.
- `active = false`, or destroying an active signer, goes back to Unrent's key (`policy.jobkey.clear` per server, signed by your signer, with passkeys) and retires the key; a retired key cannot be activated again.
- `servers_behind`: Servers (`agt_…`) not on the key the organisation wants yet (a switch waiting for a passkey, or an agent too old for BYOK).

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_byok_signer.example byok
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_byok_signer.example
  identity = {
    id = "…"
  }
}
```
