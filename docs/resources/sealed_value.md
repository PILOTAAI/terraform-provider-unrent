---
page_title: "unrent_sealed_value Resource - unrent"
subcategory: ""
description: |-
  Seals a value to an age X25519 recipient (`age1…`, e.g.
---

# unrent_sealed_value (Resource)

Seals a value to an age X25519 recipient (`age1…`, e.g. a server's public key or the backup encryption recipient) on this machine and keeps only the ciphertext (ASCII-armored, standard age: `age -d` and every Unrent server open it). Unlike `provider::unrent::seal`, it needs no secret key: a resource seals once, with fresh randomness, when it is created and when `value_version` or `recipient` changes, and never on a refresh, so the plan stays empty. `value_wo` is write-only (Terraform / OpenTofu ≥ 1.11): the plaintext is never in the plan or the state, and no request carries it (the resource makes no API call at all). `ciphertext` is in the state on purpose: only the holder of the recipient's identity can open it. Unrent's own resources seal their write-only secrets themselves; this is for sealed values used elsewhere (a file, a CI secret, another provider's resource).

## Example Usage

```terraform
# Seal a value to an age recipient for use outside Unrent (a file, a CI secret, another provider's resource), with no
# key to keep: sealed once on this machine, and again only when value_version (or the recipient) changes. The value is
# write-only (Terraform / OpenTofu 1.11 or later): never in the plan or the state; only the ciphertext is stored.
variable "webhook_signing_secret" {
  type      = string
  sensitive = true
}

resource "unrent_sealed_value" "webhook" {
  recipient     = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
  value_wo      = var.webhook_signing_secret
  value_version = "1" # change it together with the secret to seal the new value
}

# ASCII-armored age: `age -d -i key.txt` opens it on the recipient's machine.
output "sealed_webhook_secret" {
  value = unrent_sealed_value.webhook.ciphertext
}
```

## Schema

### Required

- `recipient` (String) An age X25519 recipient (`age1…`). Changing it seals the value again.
- `value_wo` (String, Sensitive, Write-only: never stored in the plan or state) The value to seal (under 64 KiB), write-only: read only when the value is sealed (on create and when `value_version` or `recipient` changes), never stored. Changing it alone seals nothing: change `value_version` with it.

### Optional

- `value_version` (String) Change it to seal a new `value_wo` (Terraform cannot see a write-only value change). After an import, setting it seals nothing.

### Read-Only

- `ciphertext` (String) The ASCII-armored age ciphertext (`-----BEGIN AGE ENCRYPTED FILE-----`): only the recipient's identity opens it.
- `id` (String) `sha256:` and the hex SHA-256 of `ciphertext`.

## Who owns each field

| Field | Owner |
|---|---|
| `ciphertext` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `recipient` | Terraform |
| `value_version` | Terraform |
| `value_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_sealed_value.example "$(base64 -w0 value.age)" # the ciphertext; in an import block: id = file("value.age")
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_sealed_value.example
  identity = {
    ciphertext = "…"
  }
}
```
