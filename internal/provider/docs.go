package provider

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// RegistryDocs renders the registry documentation (docs/index.md, docs/resources/*.md, docs/data-sources/*.md, the
// layout both registries read) from the provider's own schemas, so the docs cannot drift from the code
// (docs_test.go fails when the committed files differ). examples are the HCL snippets by file path, when present.
func RegistryDocs(examples map[string]string) (map[string]string, error) {
	srv, err := providerserver.NewProtocol6WithError(New("docs")())()
	if err != nil {
		return nil, err
	}
	resp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		return nil, err
	}
	ids, err := srv.GetResourceIdentitySchemas(context.Background(), &tfprotov6.GetResourceIdentitySchemasRequest{})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var idx strings.Builder
	idx.WriteString("---\npage_title: \"Unrent Provider\"\ndescription: |-\n  Manage an Unrent organisation through its public API.\n---\n\n# Unrent Provider\n\n")
	idx.WriteString(resp.Provider.Block.Description + "\n\n")
	idx.WriteString("Every change needs a token with the `manage` scope (deployments and variable applies also `deploy`). Jobs that need a person's passkey — deleting a service, dropping a database, storage targets, environments with an approval floor — wait for the approval (`approval_timeout`) or fail with its page; the provider never approves anything. Secret values are write-only attributes (Terraform and OpenTofu 1.11 or later), sealed to the server's public key before they are sent: they are never in the plan or the state. Every resource that seals a secret seals only to a key a server signed: an environment's key (`env.key`: `unrent_variables`) or a server's own (`app.secret`: `unrent_service_variables`, `unrent_storage_target`, `unrent_offsite_target`, `unrent_template_stack`, `unrent_service`'s repository token, `unrent_service_build`, `unrent_registry_credential`, `unrent_log_drain`, `unrent_secret_source`, `unrent_tunnel`, `unrent_ai_provider`, `unrent_domain_rules`, `unrent_server_settings`, and `unrent_mesh`, which wraps a new environment key to each member server), signed by a server that holds it with the signing key the resource pinned for that server on first use (in its private state, never in the plan). A changed server key is refused with both fingerprints until `accept_server_keys` lists the new one, and a key no server signed (agents that predate signed keys) until `trust_unattested = true`. Short-lived credentials (a database's external connection) are ephemeral resources (Terraform 1.10+, OpenTofu 1.11+): opened on each run, never stored.\n\n")
	if ex, ok := examples["examples/provider/provider.tf"]; ok {
		idx.WriteString("## Example Usage\n\n```terraform\n" + strings.TrimSpace(ex) + "\n```\n\n")
	}
	idx.WriteString("## Schema\n\n")
	writeBlock(&idx, resp.Provider.Block, "")
	out["docs/index.md"] = idx.String()
	for kind, set := range map[string]map[string]*tfprotov6.Schema{"resources": resp.ResourceSchemas, "data-sources": resp.DataSourceSchemas, "ephemeral-resources": resp.EphemeralResourceSchemas} {
		names := make([]string, 0, len(set))
		for n := range set {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			short := strings.TrimPrefix(n, "unrent_")
			label := "Resource"
			switch kind {
			case "data-sources":
				label = "Data Source"
			case "ephemeral-resources":
				label = "Ephemeral Resource"
			}
			var b strings.Builder
			fmt.Fprintf(&b, "---\npage_title: \"%s %s - unrent\"\nsubcategory: \"\"\ndescription: |-\n  %s\n---\n\n# %s (%s)\n\n%s\n\n", n, label, firstSentence(set[n].Block.Description), n, label, set[n].Block.Description)
			if ex, ok := examples[fmt.Sprintf("examples/%s/%s/%s.tf", kind, n, kind[:len(kind)-1])]; ok {
				b.WriteString("## Example Usage\n\n```terraform\n" + strings.TrimSpace(ex) + "\n```\n\n")
			}
			b.WriteString("## Schema\n\n")
			writeBlock(&b, set[n].Block, "")
			if kind == "resources" {
				b.WriteString(adoptOwnershipSection(n, set[n].Block)) // P22 F: who owns each field, what needs approval
			}
			if refused, ok := importRefused[n]; ok && kind == "resources" { // P22 gaps: seal-enroll
				fmt.Fprintf(&b, "## Import\n\n%s\n", refused)
			} else if kind == "resources" && hasImport(n) {
				fmt.Fprintf(&b, "## Import\n\n```shell\ntofu import %s.example %s\n```\n", n, importFormat[n])
				// P22 A7: or by its identity, in an import block (Terraform and OpenTofu 1.12+).
				if is, ok := ids.IdentitySchemas[n]; ok && len(is.IdentityAttributes) > 0 {
					fmt.Fprintf(&b, "\nOr by its identity in an `import` block (Terraform and OpenTofu 1.12 or later):\n\n```terraform\nimport {\n  to = %s.example\n  identity = {\n", n)
					for _, a := range is.IdentityAttributes {
						opt := ""
						if a.OptionalForImport {
							opt = " # optional"
						}
						fmt.Fprintf(&b, "    %s = \"…\"%s\n", a.Name, opt)
					}
					b.WriteString("  }\n}\n```\n")
				}
			}
			out[fmt.Sprintf("docs/%s/%s.md", kind, short)] = strings.TrimRight(b.String(), "\n") + "\n"
		}
	}
	exportRegistryDocs(resp, examples, out) // P22 F: export (functions, list resources, actions)
	// P22 F: the guides (getting started, GitHub Actions, who owns what).
	guides, err := adoptGuideDocs(resp.ResourceSchemas)
	if err != nil {
		return nil, err
	}
	for p, body := range guides {
		out[p] = body
	}
	return out, nil
}

var importFormat = map[string]string{
	"unrent_project":                  "prj_…",
	"unrent_project_role":             "<project_id>/<user_id>",
	"unrent_environment":              "<name>",
	"unrent_service":                  "<environment>/<name>",
	"unrent_service_base_spec":        "<project_id>/<service>",
	"unrent_service_volumes":          "<environment>/<service>",
	"unrent_service_variables":        "<environment>/<service>",
	"unrent_cron":                     "<environment>/<service>/<name>",
	"unrent_database":                 "<environment>/<name>",
	"unrent_database_import":          "<environment>/<database>/<import_id>",
	"unrent_database_link":            "<environment>/<database>/<service>",
	"unrent_database_pooler":          "<environment>/<database>/<server_id>/<upstream>",
	"unrent_database_migration_draft": "<dbm_id>",
	"unrent_database_volume_growth":   "<environment>/<database>",
	"unrent_domain":                   "<host>",
	"unrent_storage_target":           "<server_id>/<target_id>",
	"unrent_notification_channel":     "chn_…",
	"unrent_status_page":              "status-page",
	"unrent_status_component":         "cmp_…",
	"unrent_environment_protection":   "<environment>",
	"unrent_variables":                "project/<project_id>   # or environment/<name>",
	"unrent_branch_environments":      "<project_id>",
	"unrent_branch_environment_limit": "branch-environment-limit",
	"unrent_environment_template":     "<project_id>/<template_id>",
	"unrent_sandbox_settings":         "sandbox-settings",
	"unrent_postgres_ha":              "<environment>/<name>",
	"unrent_postgres_ha_link":         "<environment>/<cluster>/<service>",
	"unrent_volume":                   "<environment>/<name>",
	"unrent_preview_limits":           "preview-limits",
	"unrent_preview_settings":         "<environment>/<service>",
	"unrent_template_stack":           "<environment>/<name>",
	"unrent_domain_rules":             "<host>",
	"unrent_service_build":            "<environment>/<service>",
	"unrent_registry_host":            "<host>",
	"unrent_registry_credential":      "rcr_…",
	// HA maintenance requests
	"unrent_postgres_ha_router_repair":   "<environment>/<database>",
	"unrent_deployment_reconciliation":   "<deployment_id>",
	"unrent_release_decision_evaluation": "<environment>/<deployment_id>",
	"unrent_release_rehearsal_schedule":  "<environment>/<rsc_…>",
	// P22 C: status
	"unrent_status_maintenance": "mnt_…",
	"unrent_status_domain":      "<host>",
	"unrent_status_webhook":     "sub_…",
	// P22 C: scan gate and autopilot
	"unrent_scan_gate": "<environment>",
	"unrent_autopilot": "<environment>",
	// P22 C: logs
	"unrent_log_drain":    "ld_…",
	"unrent_log_settings": "<server_id>",
	// P22 C: alerts
	"unrent_alert_webhook": "whk_…",
	"unrent_alert_mute":    "mut_…",
	// P22 C: secrets
	"unrent_secret_source": "<name>",
	// P22 C: ai-backup
	"unrent_ai_provider":       "<provider_id>   # anthropic, openai_compatible, bedrock or vertex",
	"unrent_ai_budget":         "ai-budget",
	"unrent_backup_encryption": "backup-encryption",
	"unrent_offsite_target":    "<server_id>/<target_id>",
	// P22 D: ci-policy
	"unrent_ci_link":     "cil_…",
	"unrent_policy":      "policy",
	"unrent_byok_signer": "byok",
	// P22 D: compliance
	"unrent_compliance_settings":    "compliance-settings",
	"unrent_compliance_control":     "<control>   # e.g. CHG-04",
	"unrent_compliance_exception":   "cex_…",
	"unrent_compliance_change_gate": "<environment>",
	"unrent_compliance_code_gate":   "<environment>",
	"unrent_compliance_residency":   "compliance-residency",
	// P22 D: dns
	"unrent_dns_connection":  "dnc_…",
	"unrent_acme_delegation": "<zone>",
	// P22 D: members
	"unrent_member":             "<user_id>",
	"unrent_access_grant":       "<user_id>/grt_…",
	"unrent_passkey_revocation": "<user_id>/<credential_id>",
	"unrent_invitation":         "inv_…",
	"unrent_sso":                "sso",
	"unrent_sso_connection":     "ssoc_…",
	// P22 D: network
	"unrent_tunnel":  "<server_id>",
	"unrent_port":    "<server_id>",
	"unrent_ingress": "<server_id>",
	"unrent_mesh":    "<environment>",
	// P22 E: server-settings
	"unrent_server_settings": "<server_id>",
	// P22 E: cloud
	"unrent_cloud_connection":              "pcn_…",
	"unrent_cloud_connection_verification": "pcn_…",
	"unrent_server":                        "psv_…",
	// P22 gaps: seal-enroll
	"unrent_sealed_value":     "\"$(base64 -w0 value.age)\" # the ciphertext; in an import block: id = file(\"value.age\")",
	"unrent_enrollment_token": "enr_…",
	// P22 gaps: server-update-policy
	"unrent_server_update_policy": "<server_id>",
	// P22 E: a service's outbound source address on one server (docs/egress-addresses.md §7)
	"unrent_service_egress": "<environment>/<service>/<server_id>",
	// docs/service-rules.md §9: who can talk to whom inside an environment
	"unrent_service_rules": "<environment>",

	"unrent_environment_migration_review":  "<environment>/<migration_id>/<review_id>",
	"unrent_database_zonal_growth_request": "<provider_kind>/<environment>/<database>/<id>/<idempotency_key>",
}

// importRefused (P22 gaps: seal-enroll): resources whose Import section says why they cannot be imported.
var importRefused = map[string]string{
	"unrent_code_finding_decision":   "Not supported: decisions are one-shot audited actions and the API cannot reconstruct the original reason or expiry after import. Keep the decision in configuration and apply it with an admin token.",
	"unrent_customer_vex_submission": "Not supported: importing would require the original issuer-signed envelope. Keep it in configuration and apply it to the matching service incarnation.",
	"unrent_enrollment_token":        "Not supported: Unrent never returns a token again (it keeps only its hash), so an imported one would have no token, installer line or `user_data`. Create a new one; an unused old token expires within 15 minutes.",
	"unrent_release_observation":     "Not supported: importing would require the original customer-signed payload. Keep it in configuration and apply it to the matching deployment.",
	"unrent_release_rehearsal":       "Not supported: a rehearsal is a one-time request bound to a frozen release intent. Keep it in configuration; its evidence stays in Unrent after destroy.",
}

func hasImport(n string) bool { _, ok := importFormat[n]; return ok }

func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i+1]
	}
	return strings.ReplaceAll(s, "\n", " ")
}

func writeBlock(b *strings.Builder, blk *tfprotov6.SchemaBlock, prefix string) {
	groups := map[string][]*tfprotov6.SchemaAttribute{}
	for _, a := range blk.Attributes {
		g := "Read-Only"
		switch {
		case a.Required:
			g = "Required"
		case a.Optional:
			g = "Optional"
		}
		groups[g] = append(groups[g], a)
	}
	for _, g := range []string{"Required", "Optional", "Read-Only"} {
		attrs := groups[g]
		if len(attrs) == 0 {
			continue
		}
		sort.Slice(attrs, func(i, j int) bool { return attrs[i].Name < attrs[j].Name })
		fmt.Fprintf(b, "### %s%s\n\n", prefix, g)
		for _, a := range attrs {
			var flags []string
			if a.Sensitive {
				flags = append(flags, "Sensitive")
			}
			if a.WriteOnly {
				flags = append(flags, "Write-only: never stored in the plan or state")
			}
			typ := "Attributes"
			if a.Type != nil {
				typ = typeName(a.Type.String())
			}
			f := ""
			if len(flags) > 0 {
				f = ", " + strings.Join(flags, ", ")
			}
			description := strings.TrimSpace(a.Description)
			if description != "" {
				description = " " + description
			}
			fmt.Fprintf(b, "- `%s` (%s%s)%s\n", a.Name, typ, f, description)
			if a.NestedType != nil {
				for _, na := range a.NestedType.Attributes {
					fmt.Fprintf(b, "  - `%s.%s` %s\n", a.Name, na.Name, strings.TrimSpace(na.Description))
				}
			}
		}
		b.WriteString("\n")
	}
	for _, nb := range blk.BlockTypes {
		fmt.Fprintf(b, "### Block `%s`\n\n%s\n\n", nb.TypeName, nb.Block.Description)
		writeBlock(b, nb.Block, nb.TypeName+" ")
	}
}

// Examples reads examples/**/*.tf under root, by path relative to root.
func Examples(root string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(filepath.Join(root, "examples"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(p, ".tf") || strings.HasSuffix(p, ".tfquery.hcl")) { // P22 F: list examples
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out, err
}

func typeName(t string) string {
	t = strings.TrimPrefix(t, "tftypes.")
	return strings.ReplaceAll(t, "tftypes.", "")
}
