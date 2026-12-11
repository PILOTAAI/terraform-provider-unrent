---
page_title: "unrent_sandbox Data Source - unrent"
subcategory: ""
description: |-
  One sandbox by id, open or recently closed: its environment, task, source, server, status, the app or token that created it, when it expires and each service's URL.
---

# unrent_sandbox (Data Source)

One sandbox by id, open or recently closed: its environment, task, source, server, status, the app or token that created it, when it expires and each service's URL.

## Example Usage

```terraform
data "unrent_sandbox" "task" {
  id = "sbx_0123456789abcdef0123"
}

output "sandbox_live_urls" {
  value = [for s in data.unrent_sandbox.task.services : s.url if s.live]
}
```

## Schema

### Required

- `id` (String) `sbx_…`

### Read-Only

- `client` (String) The app or token that created it.
- `environment` (String)
- `expires_at` (String) When it is torn down (RFC 3339).
- `project_id` (String)
- `server_id` (String)
- `services` (Attributes)
  - `services.live` 
  - `services.name` 
  - `services.url` 
- `source` (String)
- `state` (String) `preparing` (its database is being copied), `open` or `closed`.
- `status` (String) `preparing`, `deploying`, `live`, `failed` or `closed`.
- `task` (String)
