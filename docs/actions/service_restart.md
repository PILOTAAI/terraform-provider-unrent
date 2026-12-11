---
page_title: "unrent_service_restart Action - unrent"
subcategory: ""
description: |-
  Restarts a service (a new deployment of its live release) and waits for it (Terraform 1.14 or later).
---

# unrent_service_restart (Action)

Restarts a service (a new deployment of its live release) and waits for it (Terraform 1.14 or later). A restart held for approval waits for the passkey (`approval_timeout`); the provider never approves it. OpenTofu and scripts: `unrent restart <env>/<service>`.

## Example Usage

```terraform
# Terraform 1.14 or later: terraform apply -invoke=action.unrent_service_restart.web (OpenTofu: unrent restart production/web)
action "unrent_service_restart" "web" {
  config {
    environment = "production"
    service     = "web"
  }
}
```

## Schema

### Required

- `environment` (String)
- `service` (String)

