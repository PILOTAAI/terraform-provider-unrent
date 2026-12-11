---
page_title: "unrent_template_stack Resource - unrent"
subcategory: ""
description: |-
  An app from the template catalog deployed into an environment as a stack: its databases (Unrent-managed, backed up), its volumes (snapshotted), the secrets it generates on the server, and its services, routed at its address (`domain`, else its default hostname).
---

# unrent_template_stack (Resource)

An app from the template catalog deployed into an environment as a stack: its databases (Unrent-managed, backed up), its volumes (snapshotted), the secrets it generates on the server, and its services, routed at its address (`domain`, else its default hostname). See the `unrent_templates` and `unrent_template` data sources for the catalog, each template's variables and which secrets it needs. Plain values are compared on every refresh (only the ones set here). Secret values and the setup gate password are write-only (Terraform/OpenTofu ≥ 1.11): sealed to the stack's server before they are sent, never in the plan or the state; change `secrets_version` or `setup_gate_version` to send new ones. Every change redeploys the stack, through the jobs and approvals a deploy in the console has; the catalog holds one version of each template, so a change runs it: set `version` to the catalog's (`latest_version`) to upgrade, and a stack is never moved past the version set here. Destroying it removes its services with a destructive job that waits for approvers' passkeys; its databases stay (drop them with the console or `unrent_database`), and so do its volumes unless `delete_volumes_on_destroy`. A replacement (a new environment, name, template, server, storage target or domain) is refused while the old stack's databases or volumes exist under the same names. Opening the setup gate ("setup done") is an action in the console, CLI and API. Before anything is sealed or sent, each server a value is sealed to must have signed its own key (`app.secret`, which Unrent's API relays beside it) with the signing key this resource pinned for that server on first use (in its private state, never in the plan); a key its server did not sign is refused unless the provider sets `trust_unattested`, and a changed server key unless `accept_server_keys` lists it.

## Example Usage

```terraform
variable "umami_admin_password" {
  type      = string
  sensitive = true
  ephemeral = true # never stored in the plan or the state
}

# Umami from the catalog at stats.example.com. Its database and generated secrets are made on the server; the admin
# password is sealed to the server before it leaves this machine (bump secrets_version to send a new one). version
# follows the catalog, so a new version of the template is an upgrade in the next plan; pin a number to hold it.
resource "unrent_template_stack" "stats" {
  environment     = "production"
  name            = "stats"
  template        = "umami"
  version         = data.unrent_template.umami.version
  server_id       = "agt_0123456789abcdefgh"
  domain          = "stats.example.com"
  secrets_wo      = { ADMIN_PASSWORD = var.umami_admin_password }
  secrets_version = "1"
}
```

## Schema

### Required

- `environment` (String)
- `name` (String) The stack's name: its own service; its members are `<name>-<service>`, its databases `<name without hyphens><id>`.
- `server_id` (String) The server it runs on.
- `template` (String) The template's id in the catalog (e.g. `umami`).

### Optional

- `delete_volumes_on_destroy` (Bool) On destroy, also delete its volumes after a final snapshot to `storage_id` (which must then be a tested target, not `local`). Default false: they are kept.
- `domain` (String) The domain people will use (added to the stack and verified like any domain). Default: the stack's default hostname. More domains: `unrent_domain`.
- `secrets_version` (String) Change it to send `secrets_wo` again (the stack is redeployed with them).
- `secrets_wo` (Map[String], Sensitive, Write-only: never stored in the plan or state) Secret values by name (write-only): the template's secrets that are not generated, and its sign-in credentials (shown once in the console; here you choose them). Sent at create and when `secrets_version` changes.
- `setup_gate_password_wo` (String, Sensitive, Write-only: never stored in the plan or state) The setup gate's password (user name `setup`), write-only: required by a template with a first-visitor wizard or a private route. Sent at create and when `setup_gate_version` changes.
- `setup_gate_version` (String) Change it to send a new `setup_gate_password_wo` (refused once the setup is done, unless the template keeps a private route).
- `storage_id` (String) Backup target of its databases and volumes. Default `local`.
- `variables` (Map[String]) Plain values by name; a template's defaults fill the rest (see `all_variables`). Removing one puts its default back.
- `version` (Number) The template version it runs. Set it to `latest_version` to upgrade; it must be the catalog's version at create and at every change (the catalog keeps one).

### Read-Only

- `address` (String) https://<domain or default hostname> once deployed.
- `all_variables` (Map[String]) Every plain value it renders with, defaults included.
- `gate_state` (String) closed (behind basic auth until the setup is done), open, or null without a gate.
- `id` (String)
- `latest_version` (Number) The catalog's version of the template (null once it is retired).
- `secret_names` (List[String]) Names of its secret values (given or generated on the server); never a value.
- `update_available` (Bool)

## Who owns each field

| Field | Owner |
|---|---|
| `address` | Unrent (read-only: set by the platform, shown in the console) |
| `all_variables` | Unrent (read-only: set by the platform, shown in the console) |
| `delete_volumes_on_destroy` | Terraform when set; left as it is (the console's or the default) when not |
| `domain` | Terraform |
| `environment` | Terraform |
| `gate_state` | Unrent (read-only: set by the platform, shown in the console) |
| `id` | Unrent (read-only: set by the platform, shown in the console) |
| `latest_version` | Unrent (read-only: set by the platform, shown in the console) |
| `name` | Terraform |
| `secret_names` | Unrent (read-only: set by the platform, shown in the console) |
| `secrets_version` | Terraform |
| `secrets_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `server_id` | Terraform |
| `setup_gate_password_wo` | Terraform (write-only: sealed on your machine, never in the plan or the state) |
| `setup_gate_version` | Terraform |
| `storage_id` | Terraform when set; left as it is (the console's or the default) when not |
| `template` | Terraform |
| `update_available` | Unrent (read-only: set by the platform, shown in the console) |
| `variables` | Terraform |
| `version` | Terraform when set; left as it is (the console's or the default) when not |

A change made in the console to a field Terraform owns shows as drift in the next plan, and the next apply changes it back; the console shows **Managed by Terraform** on the objects Terraform last wrote and asks before such an edit.

### What needs approval

- Every change redeploys the stack, through the jobs and approvals a deploy in the console has; the catalog holds one version of each template, so a change runs it: set `version` to the catalog's (`latest_version`) to upgrade, and a stack is never moved past the version set here.
- Destroying it removes its services with a destructive job that waits for approvers' passkeys; its databases stay (drop them with the console or `unrent_database`), and so do its volumes unless `delete_volumes_on_destroy`.

The provider never approves anything: it prints the approval page (one per apply, `Unrent-Change-Set`) and waits up to `approval_timeout`.

## Import

```shell
tofu import unrent_template_stack.example <environment>/<name>
```

Or by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):

```terraform
import {
  to = unrent_template_stack.example
  identity = {
    environment = "…"
    name = "…"
  }
}
```
