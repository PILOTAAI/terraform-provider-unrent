package provider

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func schemas(t *testing.T) *tfprotov6.GetProviderSchemaResponse {
	t.Helper()
	srv, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Errorf("%s: %s %s", d.Severity, d.Summary, d.Detail)
	}
	return resp
}

// The framework validates every schema here (e.g. a write-only attribute cannot be computed).
func TestEveryResourceAndDataSourceTheRoadmapLists(t *testing.T) {
	resp := schemas(t)
	var res, ds []string
	for k := range resp.ResourceSchemas {
		res = append(res, k)
	}
	for k := range resp.DataSourceSchemas {
		ds = append(ds, k)
	}
	sort.Strings(res)
	sort.Strings(ds)
	want := "unrent_access_grant unrent_acme_delegation unrent_ai_budget unrent_ai_provider unrent_alert_mute unrent_alert_webhook unrent_autopilot unrent_backup_encryption unrent_branch_environment_limit unrent_branch_environments unrent_byok_signer unrent_ci_link unrent_cloud_connection unrent_cloud_connection_verification unrent_code_finding_decision unrent_compliance_change_gate unrent_compliance_code_gate unrent_compliance_control unrent_compliance_exception unrent_compliance_residency unrent_compliance_settings unrent_cron unrent_customer_vex_submission unrent_database unrent_database_import unrent_database_link unrent_database_migration_draft unrent_database_pooler unrent_database_volume_growth unrent_database_zonal_growth_request unrent_deployment_reconciliation unrent_dns_connection unrent_domain unrent_domain_rules unrent_enrollment_token unrent_environment unrent_environment_migration_review unrent_environment_protection unrent_environment_template unrent_ingress unrent_invitation unrent_log_drain unrent_log_settings unrent_member unrent_mesh unrent_notification_channel unrent_offsite_target unrent_passkey_revocation unrent_policy unrent_port unrent_postgres_ha unrent_postgres_ha_link unrent_postgres_ha_router_repair unrent_preview_limits unrent_preview_settings unrent_project unrent_project_role unrent_registry_credential unrent_registry_host unrent_release_decision_evaluation unrent_release_observation unrent_release_rehearsal unrent_release_rehearsal_schedule unrent_sandbox_settings unrent_scan_gate unrent_sealed_value unrent_secret_source unrent_server unrent_server_settings unrent_server_update_policy unrent_service unrent_service_base_spec unrent_service_build unrent_service_egress unrent_service_rules unrent_service_variables unrent_service_volumes unrent_sso unrent_sso_connection unrent_status_component unrent_status_domain unrent_status_maintenance unrent_status_page unrent_status_webhook unrent_storage_target unrent_template_stack unrent_tunnel unrent_variables unrent_volume"
	if strings.Join(res, " ") != want {
		t.Fatalf("resources: %v", res)
	}
	if strings.Join(ds, " ") != "unrent_cloud_inventory unrent_customer_vex unrent_database_connection_reconciliation unrent_database_control_plane unrent_database_control_record unrent_database_ha_placement unrent_database_migration_cutover unrent_database_provider_volume_growth unrent_database_replica unrent_database_residency_evaluation unrent_database_route_change unrent_database_volume unrent_databases unrent_deployments unrent_environment_migration unrent_environment_templates unrent_environments unrent_member_access unrent_members unrent_postgres_failback unrent_project unrent_release_activations unrent_releases unrent_sandbox unrent_sandboxes unrent_servers unrent_service_config unrent_services unrent_shared_config_link unrent_source_connection unrent_source_sarif unrent_template unrent_templates" {
		t.Fatalf("data sources: %v", ds)
	}
}

// Secret material is only ever in write-only attributes (never in the plan or the state), all named *_wo and
// sensitive; nothing named like a secret is a normal attribute.
func TestSecretsAreWriteOnly(t *testing.T) {
	resp := schemas(t)
	found := 0
	for name, s := range resp.ResourceSchemas {
		var walk func(prefix string, attrs []*tfprotov6.SchemaAttribute)
		walk = func(prefix string, attrs []*tfprotov6.SchemaAttribute) {
			for _, a := range attrs {
				n := prefix + a.Name
				if strings.HasSuffix(a.Name, "_wo") {
					found++
					if !a.WriteOnly || !a.Sensitive || a.Computed {
						t.Errorf("%s.%s must be write-only, sensitive and not computed", name, n)
					}
				} else if a.WriteOnly {
					t.Errorf("%s.%s is write-only but not named *_wo", name, n)
				}
				// P22 gaps: enrollment-token: the one secret kept in the state by design (one use within 15 minutes, the
				// join held for an admin's passkey; docs/terraform.md), and it must be sensitive.
				if stateSecretByDesign[name+"."+n] {
					if !a.Sensitive {
						t.Errorf("%s.%s is kept in the state by design and must be sensitive", name, n)
					}
					continue
				}
				for _, bad := range []string{"password", "secret_value", "token", "access_key", "private_key"} {
					if strings.Contains(a.Name, bad) && !a.WriteOnly {
						t.Errorf("%s.%s looks like a secret but is stored in the state", name, n)
					}
				}
				if a.NestedType != nil {
					walk(n+".", a.NestedType.Attributes)
				}
			}
		}
		walk("", s.Block.Attributes)
	}
	if found != 27 { // P22 gaps: seal-enroll plus the status webhook's URL and signing secret; unrent_database_import.password_wo
		t.Fatalf("expected 27 write-only attributes (every write-only secret attribute of the provider; see docs/terraform.md §3), found %d", found)
	}
	if !resp.Provider.Block.Attributes[indexOf(resp.Provider.Block.Attributes, "token")].Sensitive {
		t.Fatal("the provider token must be sensitive")
	}
}

// stateSecretByDesign (P22 gaps: enrollment-token): secret attributes stored in the state on purpose, each sensitive.
var stateSecretByDesign = map[string]bool{
	"unrent_enrollment_token.token": true,
}

func indexOf(attrs []*tfprotov6.SchemaAttribute, name string) int {
	for i, a := range attrs {
		if a.Name == name {
			return i
		}
	}
	return -1
}

// Identifiers are validated at plan time with the API's own patterns.
func TestPlanTimeValidators(t *testing.T) {
	for re, cases := range map[string]map[string]bool{
		envRe.String():      {"production": true, "pr-12": true, "Prod": false, "p": false, "a_b": false},
		nameRe.String():     {"web": true, "w": false, "web_1": false},
		dbRe.String():       {"shop": true, "shop_eu": true, "Shop": false, "1db": false},
		hostRe.String():     {"app.example.com": true, "*.example.com": true, "App.example.com": false, "example": false},
		cronExprRe.String(): {"0 3 * * *": true, "@daily": false, "0 3 * *": false},
		variableRe.String(): {"DATABASE_URL": true, "lower": false, "1A": false},
	} {
		r := regexpMust(re)
		for v, ok := range cases {
			if r.MatchString(v) != ok {
				t.Errorf("%s on %q: want %v", re, v, ok)
			}
		}
	}
}
