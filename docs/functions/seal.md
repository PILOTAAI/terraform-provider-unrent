---
page_title: "seal function - unrent"
subcategory: ""
description: |-
  Seal a value to an age recipient
---

# function: seal

Encrypts `value` to an age X25519 recipient (`age1…`, e.g. a server's public key or the backup encryption recipient) and returns it ASCII-armored; only the holder of the matching identity opens it (`age -d`). The result is the same for the same recipient, value and `key`, so a plan stays empty, and unpredictable without the key: keep `key` secret (at least 32 bytes, e.g. `random_bytes.seal.base64` with `length = 32`) and change it to re-seal. Unrent's own resources seal their write-only secrets themselves; this is for values used elsewhere. To seal without a key to keep, use the `unrent_sealed_value` resource: it seals once (and again only when its `value_version` changes) and stores the ciphertext, while the value stays write-only.

## Example Usage

```terraform
# Seal a value to an age recipient for use outside Unrent (a file, a CI secret, another provider).
# Keep the key secret and stable, e.g. random_bytes (hashicorp/random) with length = 32: its base64 result.
variable "seal_key" {
  type      = string
  sensitive = true
}

variable "deploy_hook_secret" {
  type      = string
  sensitive = true
}

output "sealed_hook_secret" {
  value     = provider::unrent::seal("age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p", var.deploy_hook_secret, var.seal_key)
  sensitive = true
}
```

## Signature

```text
seal(recipient String, value String, key String) String
```

## Arguments

1. `recipient` (String) An age X25519 recipient (`age1…`).
2. `value` (String) The value to seal (under 64 KiB). Pass a sensitive value: the plaintext stays on this machine.
3. `key` (String) A secret of at least 32 bytes that keeps the result stable from run to run; anyone who has it and the ciphertext can test guesses of the value.
