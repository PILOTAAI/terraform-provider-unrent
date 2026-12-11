---
page_title: "Who owns what, and what needs approval"
subcategory: "Guides"
description: |-
  For every resource: the fields an unrent.toml can set, and what waits for a person's passkey.
---

# Who owns what, and what needs approval

Terraform owns every field it sets. Three things are not Terraform's: fields an `unrent.toml` in a service's repository sets (the file wins; the provider refuses a change to them at plan time unless `override_file = true`), read-only fields Unrent sets, and every passkey approval, which a person gives in the console. Each resource's page has the field-by-field table. Generated from the provider's schemas.

| Resource | Fields an `unrent.toml` can set | Needs approval |
|---|---|---|
| [`unrent_access_grant`](../resources/access_grant.md) | — | yes (see the page) |
| [`unrent_acme_delegation`](../resources/acme_delegation.md) | — | none documented |
| [`unrent_ai_budget`](../resources/ai_budget.md) | — | none documented |
| [`unrent_ai_provider`](../resources/ai_provider.md) | — | yes (see the page) |
| [`unrent_alert_mute`](../resources/alert_mute.md) | — | none documented |
| [`unrent_alert_webhook`](../resources/alert_webhook.md) | — | none documented |
| [`unrent_autopilot`](../resources/autopilot.md) | — | yes (see the page) |
| [`unrent_backup_encryption`](../resources/backup_encryption.md) | — | yes (see the page) |
| [`unrent_branch_environment_limit`](../resources/branch_environment_limit.md) | — | none documented |
| [`unrent_branch_environments`](../resources/branch_environments.md) | — | none documented |
| [`unrent_byok_signer`](../resources/byok_signer.md) | — | yes (see the page) |
| [`unrent_ci_link`](../resources/ci_link.md) | — | yes (see the page) |
| [`unrent_cloud_connection`](../resources/cloud_connection.md) | — | none documented |
| [`unrent_cloud_connection_verification`](../resources/cloud_connection_verification.md) | — | none documented |
| [`unrent_code_finding_decision`](../resources/code_finding_decision.md) | — | none documented |
| [`unrent_compliance_change_gate`](../resources/compliance_change_gate.md) | — | yes (see the page) |
| [`unrent_compliance_code_gate`](../resources/compliance_code_gate.md) | — | yes (see the page) |
| [`unrent_compliance_control`](../resources/compliance_control.md) | — | none documented |
| [`unrent_compliance_exception`](../resources/compliance_exception.md) | — | yes (see the page) |
| [`unrent_compliance_residency`](../resources/compliance_residency.md) | — | yes (see the page) |
| [`unrent_compliance_settings`](../resources/compliance_settings.md) | — | none documented |
| [`unrent_cron`](../resources/cron.md) | — | none documented |
| [`unrent_customer_vex_submission`](../resources/customer_vex_submission.md) | — | yes (see the page) |
| [`unrent_database`](../resources/database.md) | — | yes (see the page) |
| [`unrent_database_import`](../resources/database_import.md) | — | yes (see the page) |
| [`unrent_database_link`](../resources/database_link.md) | — | yes (see the page) |
| [`unrent_database_migration_draft`](../resources/database_migration_draft.md) | — | none documented |
| [`unrent_database_pooler`](../resources/database_pooler.md) | — | none documented |
| [`unrent_database_volume_growth`](../resources/database_volume_growth.md) | — | yes (see the page) |
| [`unrent_database_zonal_growth_request`](../resources/database_zonal_growth_request.md) | — | yes (see the page) |
| [`unrent_deployment_reconciliation`](../resources/deployment_reconciliation.md) | — | none documented |
| [`unrent_dns_connection`](../resources/dns_connection.md) | — | none documented |
| [`unrent_domain`](../resources/domain.md) | — | none documented |
| [`unrent_domain_rules`](../resources/domain_rules.md) | — | none documented |
| [`unrent_enrollment_token`](../resources/enrollment_token.md) | — | yes (see the page) |
| [`unrent_environment`](../resources/environment.md) | — | yes (see the page) |
| [`unrent_environment_migration_review`](../resources/environment_migration_review.md) | — | yes (see the page) |
| [`unrent_environment_protection`](../resources/environment_protection.md) | — | yes (see the page) |
| [`unrent_environment_template`](../resources/environment_template.md) | — | none documented |
| [`unrent_ingress`](../resources/ingress.md) | — | yes (see the page) |
| [`unrent_invitation`](../resources/invitation.md) | — | yes (see the page) |
| [`unrent_log_drain`](../resources/log_drain.md) | — | yes (see the page) |
| [`unrent_log_settings`](../resources/log_settings.md) | — | yes (see the page) |
| [`unrent_member`](../resources/member.md) | — | yes (see the page) |
| [`unrent_mesh`](../resources/mesh.md) | — | yes (see the page) |
| [`unrent_notification_channel`](../resources/notification_channel.md) | — | none documented |
| [`unrent_offsite_target`](../resources/offsite_target.md) | — | yes (see the page) |
| [`unrent_passkey_revocation`](../resources/passkey_revocation.md) | — | yes (see the page) |
| [`unrent_policy`](../resources/policy.md) | — | yes (see the page) |
| [`unrent_port`](../resources/port.md) | — | yes (see the page) |
| [`unrent_postgres_ha`](../resources/postgres_ha.md) | — | yes (see the page) |
| [`unrent_postgres_ha_link`](../resources/postgres_ha_link.md) | — | none documented |
| [`unrent_postgres_ha_router_repair`](../resources/postgres_ha_router_repair.md) | — | yes (see the page) |
| [`unrent_preview_limits`](../resources/preview_limits.md) | — | none documented |
| [`unrent_preview_settings`](../resources/preview_settings.md) | — | none documented |
| [`unrent_project`](../resources/project.md) | — | none documented |
| [`unrent_project_role`](../resources/project_role.md) | — | none documented |
| [`unrent_registry_credential`](../resources/registry_credential.md) | — | none documented |
| [`unrent_registry_host`](../resources/registry_host.md) | — | none documented |
| [`unrent_release_decision_evaluation`](../resources/release_decision_evaluation.md) | — | yes (see the page) |
| [`unrent_release_observation`](../resources/release_observation.md) | — | none documented |
| [`unrent_release_rehearsal`](../resources/release_rehearsal.md) | — | yes (see the page) |
| [`unrent_release_rehearsal_schedule`](../resources/release_rehearsal_schedule.md) | — | yes (see the page) |
| [`unrent_sandbox_settings`](../resources/sandbox_settings.md) | — | none documented |
| [`unrent_scan_gate`](../resources/scan_gate.md) | — | yes (see the page) |
| [`unrent_sealed_value`](../resources/sealed_value.md) | — | none documented |
| [`unrent_secret_source`](../resources/secret_source.md) | — | yes (see the page) |
| [`unrent_server`](../resources/server.md) | — | yes (see the page) |
| [`unrent_server_settings`](../resources/server_settings.md) | — | yes (see the page) |
| [`unrent_server_update_policy`](../resources/server_update_policy.md) | — | yes (see the page) |
| [`unrent_service`](../resources/service.md) | `port`, `memory_mb`, `health_check_path`, `replicas`, `builder`, `isolation`, `watch_paths`, `repository` | yes (see the page) |
| [`unrent_service_base_spec`](../resources/service_base_spec.md) | — | none documented |
| [`unrent_service_build`](../resources/service_build.md) | — | yes (see the page) |
| [`unrent_service_egress`](../resources/service_egress.md) | `ipv4`, `ipv6`, `on_missing` | yes (see the page) |
| [`unrent_service_rules`](../resources/service_rules.md) | `mode`, `intra_service` | yes (see the page) |
| [`unrent_service_variables`](../resources/service_variables.md) | `variables`, `references`, `secrets_wo` | yes (see the page) |
| [`unrent_service_volumes`](../resources/service_volumes.md) | — | none documented |
| [`unrent_sso`](../resources/sso.md) | — | yes (see the page) |
| [`unrent_sso_connection`](../resources/sso_connection.md) | — | none documented |
| [`unrent_status_component`](../resources/status_component.md) | — | none documented |
| [`unrent_status_domain`](../resources/status_domain.md) | — | none documented |
| [`unrent_status_maintenance`](../resources/status_maintenance.md) | — | none documented |
| [`unrent_status_page`](../resources/status_page.md) | — | none documented |
| [`unrent_status_webhook`](../resources/status_webhook.md) | — | none documented |
| [`unrent_storage_target`](../resources/storage_target.md) | — | yes (see the page) |
| [`unrent_template_stack`](../resources/template_stack.md) | — | yes (see the page) |
| [`unrent_tunnel`](../resources/tunnel.md) | — | none documented |
| [`unrent_variables`](../resources/variables.md) | `variables`, `references`, `secrets_wo` | yes (see the page) |
| [`unrent_volume`](../resources/volume.md) | — | yes (see the page) |

What stays outside Terraform on purpose: sign-up, the organisation and the first passkey; the first API token or CI link; every passkey approval; billing; support access grants; OAuth app installs (GitHub App, GitLab, Bitbucket).
