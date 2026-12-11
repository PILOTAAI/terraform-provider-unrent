---
page_title: "unrent_release_activations Data Source - unrent"
subcategory: ""
description: |-
  Agent-signed activation receipts available for a deployment.
---

# unrent_release_activations (Data Source)

Agent-signed activation receipts available for a deployment. Requires read access to the deployment's environment.

## Example Usage

```terraform
data "unrent_release_activations" "release" {
  deployment_id = "dep_0123456789abcdef0123"
}

output "release_activations" {
  value = jsondecode(data.unrent_release_activations.release.activations_json)
}

output "release_intent" {
  value = data.unrent_release_activations.release.intent_json == null ? null : jsondecode(data.unrent_release_activations.release.intent_json)
}

output "release_decisions" {
  value = jsondecode(data.unrent_release_activations.release.decisions_json)
}
```

## Schema

### Required

- `deployment_id` (String) The deployment ID.

### Read-Only

- `activations_json` (String) A JSON array of available receipts and their signer information. An empty array provides no evidence of activation.
- `decisions_json` (String) Latest immutable allow or hold decision bundles per placement, including policy and signed observations for independent verification.
- `intent_json` (String) The immutable release intent captured before activation, or null for deployments created before intent capture was available.
- `policy_json` (String) The integrity-checked current policy for the frozen scope, including its current revision and whether it supersedes the intent revision; null for deployments without release policy.
- `suites_json` (String) Passkey-approved customer HTTP regression suite registrations scoped to the deployment's exact resource incarnation.
