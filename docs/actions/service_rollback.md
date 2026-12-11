---
page_title: "unrent_service_rollback Action - unrent"
subcategory: ""
description: |-
  Rolls a service back to its previous release, or to one by digest (no rebuild), and waits for the deployment (Terraform 1.14 or later).
---

# unrent_service_rollback (Action)

Rolls a service back to its previous release, or to one by digest (no rebuild), and waits for the deployment (Terraform 1.14 or later). Held for approval where the environment requires it; the provider waits for the passkey and never approves. If `unrent_service.image` is managed by Terraform, change it too, or the next apply deploys it again. OpenTofu and scripts: `unrent rollback <env>/<service>`.

## Example Usage

```terraform
# Terraform 1.14 or later: terraform apply -invoke=action.unrent_service_rollback.web (OpenTofu: unrent rollback production/web)
action "unrent_service_rollback" "web" {
  config {
    environment = "production"
    service     = "web"
    # digest  = "sha256:…" # a release from the unrent_releases data source; default the previous one
  }
}
```

## Schema

### Required

- `environment` (String)
- `service` (String)

### Optional

- `digest` (String) The release to roll back to (`sha256:…`, see the `unrent_releases` data source); default the previous one.

