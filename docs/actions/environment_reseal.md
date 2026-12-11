---
page_title: "unrent_environment_reseal Action - unrent"
subcategory: ""
description: |-
  Re-seals a cloned environment's secrets from its source environment's key to its own, on a server that holds both (Terraform 1.14 or later).
---

# unrent_environment_reseal (Action)

Re-seals a cloned environment's secrets from its source environment's key to its own, on a server that holds both (Terraform 1.14 or later). The job is always held for approval (`policy.envkey.reseal`: one approver, two from a production-tier source); the provider prints the page, waits for the passkeys and never approves. No secret value passes through Terraform. OpenTofu and scripts: `unrent reseal <env>`.

## Example Usage

```terraform
# Terraform 1.14 or later, after cloning production into staging: re-seal the clone's secrets to its own key.
# Always held for approval (one approver, two from a production-tier source). OpenTofu: unrent reseal staging
action "unrent_environment_reseal" "staging" {
  config {
    environment = "staging"
    from        = "production"
    names       = ["web/STRIPE_KEY", "@env/SENTRY_DSN"]
  }
}
```

## Schema

### Required

- `environment` (String) The clone whose secrets are missing.

### Optional

- `from` (String) The source environment (default: the one the clone was made from).
- `names` (List[String]) Only these secrets, as `<service>/<NAME>` or `@env/<NAME>` (default: every missing one).

