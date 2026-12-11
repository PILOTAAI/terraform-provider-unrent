---
page_title: "unrent_members Data Source - unrent"
subcategory: ""
description: |-
  Members of the organisation (for `unrent_project_role.user_id`).
---

# unrent_members (Data Source)

Members of the organisation (for `unrent_project_role.user_id`). People join by signing in with a passkey; that is not a Terraform step.

## Example Usage

```terraform
data "unrent_members" "all" {}

output "approvers" {
  value = [for m in data.unrent_members.all.members : m.email if m.approver]
}
```

## Schema

### Read-Only

- `members` (Attributes)
  - `members.approver` 
  - `members.email` 
  - `members.id` 
  - `members.name` 
  - `members.restricted` Sees and does nothing beyond their project roles and grants (docs/members.md §3).
  - `members.role` 
  - `members.status` `active` or `suspended` (docs/members.md §2).
