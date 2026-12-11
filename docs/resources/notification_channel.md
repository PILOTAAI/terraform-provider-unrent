---
page_title: "unrent_notification_channel Resource - unrent"
subcategory: ""
description: |-
  A channel every alert of the organisation goes to: Slack, Discord, Microsoft Teams, Telegram, ntfy, Pushover or PagerDuty.
---

# unrent_notification_channel (Resource)

A channel every alert of the organisation goes to: Slack, Discord, Microsoft Teams, Telegram, ntfy, Pushover or PagerDuty. Its settings (webhook URLs, tokens) are write-only: sent once, checked and sealed by Unrent, never returned, never in the plan or state. Changing `settings_version` sends the new settings to the same channel (checked and sealed again by Unrent). Needs an org admin.

## Example Usage

```terraform
variable "slack_webhook" {
  type      = string
  sensitive = true
  ephemeral = true
}

resource "unrent_notification_channel" "ops" {
  type             = "slack"
  name             = "#ops"
  min_severity     = "critical"
  settings_wo      = { url = var.slack_webhook }
  settings_version = "1" # change to replace the channel with new settings
}
```

## Schema

### Required

- `settings_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) slack, discord, teams: `url`; ntfy: `url` and optional `token`; telegram: `bot_token`, `chat_id`; pushover: `token`, `user`; pagerduty: `routing_key`.
- `type` (String)

### Optional

- `enabled` (Bool)
- `min_severity` (String)
- `name` (String)
- `settings_version` (String) Change it to send the current `settings_wo` to the channel (in place; the channel keeps its id).

### Read-Only

- `display` (String) A masked hint of the destination.
- `id` (String)

## Who owns each field

| Field | Owner |
|---|---|
| `display` | Unrent (read-only: set by the platform, shown in the console) |
| `enabled` | Terraform when set; left as it is (the console's or the default) when not |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `min_severity` | Terraform when set; left as it is (the console's or the default) when not |
| `name` | Terraform when set; left as it is (the console's or the default) when not |
| `settings_version` | Terraform |
| `settings_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `type` | Terraform |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

Nothing this resource does is documented as waiting for a passkey: the token needs the `manage` scope and the role the console asks for. A job held by an environment's approval floor is waited for like any other.

## Import

```shell
tofu import unrent_notification_channel.example chn_…
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_notification_channel.example
  identity = {
    id = "…"
  }
}
```
