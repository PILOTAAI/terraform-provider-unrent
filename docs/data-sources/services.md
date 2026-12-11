---
page_title: "unrent_services Data Source - unrent"
subcategory: ""
description: |-
  The organisation's services (by environment, then name), or those of one `environment`: where each runs, its image and port, its state and the digest that is live.
---

# unrent_services (Data Source)

The organisation's services (by environment, then name), or those of one `environment`: where each runs, its image and port, its state and the digest that is live. Manage one with `unrent_service`.

## Example Usage

```terraform
data "unrent_services" "production" {
  environment = "production"
}

output "services_not_running" {
  value = [for s in data.unrent_services.production.services : s.id if s.state != "running"]
}
```

## Schema

### Optional

- `environment` (String) Only the services of this environment.

### Read-Only

- `services` (Attributes)
  - `services.environment` 
  - `services.id` `<environment>/<name>` (the import id of `unrent_service`).
  - `services.image` 
  - `services.live_digest` The image digest that is live; null before the first deploy.
  - `services.name` 
  - `services.port` 
  - `services.server_id` The server it runs on (`agt_…`).
  - `services.server_name` That server's hostname; null until it reported one.
  - `services.source_type` Where its image comes from: `image`, or a repository it builds (e.g. `github`).
  - `services.state` `running`, `stopped`, `failed`, `restarting`, `deploying`, `never_deployed` or `unknown` (the server has not reported lately).
