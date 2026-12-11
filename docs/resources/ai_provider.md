---
page_title: "unrent_ai_provider Resource - unrent"
subcategory: ""
description: |-
  An AI provider for Explain this failure and Ask AI (docs/ai-providers.md): `anthropic`, `openai_compatible`, `bedrock` or `vertex`, with its models, key and endpoint.
---

# unrent_ai_provider (Resource)

An AI provider for Explain this failure and Ask AI (docs/ai-providers.md): `anthropic`, `openai_compatible`, `bedrock` or `vertex`, with its models, key and endpoint. One resource per provider. The key is write-only: sealed on this machine to every server, never in the plan or the state; only its last four characters are stored. The endpoint (not for Anthropic, whose is built in) is a policy job on every server: the provider prints the approval page and waits for approvers' passkeys. Needs an org admin. Destroy removes the key and the endpoint, and switches Ask AI back to Anthropic when this provider was the active one. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "bedrock_credentials" {
  type      = string # {"access_key_id":"AKIA…","secret_access_key":"…"}
  sensitive = true
  ephemeral = true
}

# Ask AI through Amazon Bedrock in the EU. The credentials are sealed on this machine to every server; the endpoint is
# a policy job on every server: the apply waits until approvers approve it with their passkeys in the console.
resource "unrent_ai_provider" "bedrock" {
  provider_id      = "bedrock"
  active           = true
  extraction_model = "eu.anthropic.claude-haiku-4-5-20251001-v1:0"
  diagnosis_model  = "eu.anthropic.claude-sonnet-4-5-20250929-v1:0"
  endpoint = {
    region = "eu-central-1"
  }
  key_wo      = var.bedrock_credentials
  key_version = "1"
}
```

## Schema

### Required

- `provider_id` (String) `anthropic`, `openai_compatible`, `bedrock` or `vertex`.

### Optional

- `active` (Bool) `true`: the provider Ask AI uses (set it on one provider only). `false` on a provider other than Anthropic: not used (when it was, Anthropic is again). Unset: not managed here (the state shows whether it is). Anthropic is what Ask AI uses when no other provider is active, so it takes no `false`.
- `diagnosis_model` (String) The model that writes the diagnosis (see `extraction_model`).
- `endpoint` (Attributes) Where a provider other than Anthropic is reached. `openai_compatible`: `flavor` and `base_url` (`allow_private` for one on your own network, plain http allowed only then); `bedrock`: `region`; `vertex`: `region` and `project`. A policy job on every server (`policy.ai.endpoint.set`): a server sends nothing there until approvers sign it. Unset: the provider has no endpoint (one set in the console is removed).
  - `endpoint.allow_private` A self-hosted OpenAI-compatible server on your own network (private or loopback address, or plain http).
  - `endpoint.base_url` `http(s)://host[:port][/path]`, no trailing slash, no credentials.
  - `endpoint.flavor` 
  - `endpoint.project` The Google Cloud project id (Vertex).
  - `endpoint.region` An AWS region (`eu-central-1`) or a Google Cloud location (`europe-west4`, `global`).
- `extraction_model` (String) The model that extracts the evidence. Anthropic: one of the allow-listed models; others: your model id. Set with `diagnosis_model`; required to make a provider other than Anthropic active.
- `key_version` (String) Change it to send a new `key_wo`.
- `key_wo` (String, Sensitive, Write-only: never stored in the plan or state) The key (write-only, Terraform/OpenTofu ≥ 1.11): an Anthropic or OpenAI-compatible API key, or the JSON credentials of Bedrock (`access_key_id` and `secret_access_key`, or `api_key`) or Vertex (a service account key file). Sealed here to every server; a server enrolled later gets it at the next apply (the plan shows `key_sealed_to` changing). Unset: the key is not managed here.

### Read-Only

- `endpoint_host` (String) The host evidence goes to.
- `endpoint_set_on` (List[String]) The servers that hold the endpoint in their signed policy (sorted; every server for Anthropic).
- `id` (String) The provider.
- `key_last4` (String) The last four characters of the stored key (the console shows the same).
- `key_sealed_to` (List[String]) The servers the key is sealed to (sorted).
- `servers` (List[String]) Every server of the organisation (sorted).

## Who owns each field

| Field | Owner |
|---|---|
| `active` | Terraform when set; left as it is (the console's or the default) when not |
| `diagnosis_model` | Terraform when set; left as it is (the console's or the default) when not |
| `endpoint` | Terraform |
| `endpoint_host` | Unrent (read-only: set by the platform, shown in the console) |
| `endpoint_set_on` | Unrent (read-only: set by the platform, shown in the console) |
| `extraction_model` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `key_last4` | Unrent (read-only: set by the platform, shown in the console) |
| `key_sealed_to` | Unrent (read-only: set by the platform, shown in the console) |
| `key_version` | Terraform |
| `key_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `provider_id` | Terraform |
| `servers` | Unrent (read-only: set by the platform, shown in the console) |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- The endpoint (not for Anthropic, whose is built in) is a policy job on every server: the provider prints the approval page and waits for approvers' passkeys.
- `endpoint`: A policy job on every server (`policy.ai.endpoint.set`): a server sends nothing there until approvers sign it.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_ai_provider.example <provider_id>   # anthropic, openai_compatible, bedrock or vertex
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_ai_provider.example
  identity = {
    provider_id = "…"
  }
}
```
