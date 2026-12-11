// Package provider is the Unrent provider for Terraform and OpenTofu (docs/terraform.md), built on the Terraform
// Plugin Framework. It manages an organisation's projects, environments, services, variables, databases and links,
// domains, crons, storage targets, notification channels, status page and project roles through the public API
// only (https://api.unrent.dev/v1). Jobs that need a person's passkey are never bypassed: the provider prints the
// approval page and waits for it (approval_timeout), or fails with it. Secret values are write-only attributes,
// sealed to the server's public key before they leave the machine, so they are never in the plan or the state.
package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// DefaultAPI is the public API's origin.
const DefaultAPI = "https://api.unrent.dev"

var (
	_ provider.Provider                       = (*unrentProvider)(nil)
	_ provider.ProviderWithEphemeralResources = (*unrentProvider)(nil)
)

type unrentProvider struct {
	version string
	// getenv and httpClient are swappable in tests.
	getenv     func(string) string
	httpClient *http.Client
}

// New returns the provider factory providerserver.NewProtocol6 serves.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &unrentProvider{version: version, getenv: os.Getenv} }
}

type githubActionsModel struct {
	Environment types.String `tfsdk:"environment"`
}

type providerModel struct {
	APIURL            types.String        `tfsdk:"api_url"`
	Org               types.String        `tfsdk:"org"`
	Token             types.String        `tfsdk:"token"`
	AllowInsecureHTTP types.Bool          `tfsdk:"allow_insecure_http"`
	GitHubActions     *githubActionsModel `tfsdk:"github_actions"`
	ApprovalTimeout   types.String        `tfsdk:"approval_timeout"`
	JobTimeout        types.String        `tfsdk:"job_timeout"`
	// docs/agent-keys.md §8.1: which server keys a secret may be sealed under (agent_trust.go).
	AcceptServerKeys types.List `tfsdk:"accept_server_keys"`
	TrustUnattested  types.Bool `tfsdk:"trust_unattested"`
}

func (p *unrentProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "unrent"
	resp.Version = p.version
}

var durationRe = regexp.MustCompile(`^[0-9]+(s|m|h)$`)

func (p *unrentProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage an Unrent organisation (https://unrent.dev) through its public API. Jobs that need a person's passkey print the approval page and wait for it; secret values are write-only and sealed to the server before they are sent.",
		Attributes: map[string]schema.Attribute{
			"api_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The API origin (default `https://api.unrent.dev`, or `UNRENT_API`).",
				Validators:          []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^https?://[^/?#]+$`), "an origin such as https://api.unrent.dev")},
			},
			"allow_insecure_http": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Development only: permit `http://127.0.0.1:<port>` or `http://[::1]:<port>` for the API, its OAuth metadata and a local GitHub OIDC stand-in. Other cleartext endpoints are always refused before a credential is sent.",
			},
			"org": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The organisation id (`org_…`, or `UNRENT_ORG`). A token belongs to one organisation, so this is only needed for a GitHub Actions exchange; otherwise it is checked against the token's.",
				Validators:          []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^org_[0-9a-z]{16,32}$`), "an organisation id (org_…)")},
			},
			"token": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "A personal token (`unr_pat_…`) with the `read` and `manage` scopes, or `UNRENT_TOKEN`. Without one the provider uses `github_actions`, then the token of `unrent login`.",
			},
			"approval_timeout": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How long to wait for a person to approve a held job with a passkey, e.g. `15m` (default). `0s` fails at once with the approval page.",
				Validators:          []validator.String{stringvalidator.RegexMatches(durationRe, "a duration such as 30s, 15m or 1h")},
			},
			"job_timeout": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "How long to wait for a server to finish a job (a deployment, a database, a cron), e.g. `10m` (default).",
				Validators:          []validator.String{stringvalidator.RegexMatches(durationRe, "a duration such as 30s, 15m or 1h")},
			},
			// docs/agent-keys.md §8.1 (agent_trust.go): the CLI's --accept-server-key and --trust-unattested.
			"accept_server_keys": schema.ListAttribute{
				Optional:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Changed server signing keys to accept, as `SHA256:…` fingerprints (the CLI's `--accept-server-key`). Before any resource seals a secret to a key Unrent's API names (an environment's key, or a server's own: `unrent_variables`, `unrent_service_variables`, `unrent_storage_target`, `unrent_mesh` and every other resource that seals to a server), a server that holds that key must have signed it with its own signing key, and that signing key must be the one the resource pinned for the server on first use (kept in the resource's private state, never in the plan). A changed key is refused with both fingerprints until its new fingerprint is listed here: check it first with whoever runs the server (a key rotation or a new enrollment), for example against `unrent servers show <server>` on a computer whose CLI used it.",
				Validators:          []validator.List{listvalidator.ValueStringsAre(stringvalidator.RegexMatches(fingerprintRe, "a server key fingerprint, SHA256: and 43 base64 characters"))},
			},
			"trust_unattested": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Seal to a key no server signed (default `false`; the CLI's `--trust-unattested`): servers whose agents predate signed keys, or an API that left the signatures out. It trusts Unrent's API for that key, with a warning; a signature that is relayed and does not verify is refused all the same.",
			},
		},
		Blocks: map[string]schema.Block{
			"github_actions": schema.SingleNestedBlock{
				MarkdownDescription: "Exchange the running GitHub Actions job's OIDC token for a ten-minute token bound to one environment (the repository must be linked in Settings → CI; the job needs `permissions: id-token: write`). Renewed when it expires during a long apply.",
				Attributes: map[string]schema.Attribute{
					"environment": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "The Unrent environment the repository is linked to.",
						Validators:          []validator.String{envValidator()},
					},
				},
			},
		},
	}
}

func durationOr(v types.String, def time.Duration) time.Duration {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return def
	}
	d, err := time.ParseDuration(v.ValueString())
	if err != nil {
		return def
	}
	return d
}

func firstSet(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (p *unrentProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	getenv := p.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	h := p.httpClient
	if h == nil {
		h = &http.Client{Timeout: 60 * time.Second, CheckRedirect: client.NoRedirects}
	}
	api := strings.TrimRight(firstSet(m.APIURL.ValueString(), getenv("UNRENT_API"), DefaultAPI), "/")
	if err := secureAPIOrigin(api, m.AllowInsecureHTTP.ValueBool()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("api_url"), "The API origin is not secure", err.Error())
		return
	}
	org := firstSet(m.Org.ValueString(), getenv("UNRENT_ORG"))
	c := &client.Client{
		API:             api,
		Org:             org,
		ChangeSet:       client.NewChangeSet(), // docs/terraform-v2.md §4: one per plan/apply process
		HTTP:            h,
		UserAgent:       badgeUserAgent(p.version, req.TerraformVersion, badgeParentProcessName()), // P22 F: console badge
		ApprovalTimeout: durationOr(m.ApprovalTimeout, 15*time.Minute),
		JobTimeout:      durationOr(m.JobTimeout, 10*time.Minute),
		Log:             func(ctx context.Context, msg string) { tflog.Warn(ctx, msg) },
		TrustUnattested: m.TrustUnattested.ValueBool(),
	}
	if !m.AcceptServerKeys.IsNull() && !m.AcceptServerKeys.IsUnknown() {
		resp.Diagnostics.Append(m.AcceptServerKeys.ElementsAs(ctx, &c.AcceptServerKeys, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	token := firstSet(m.Token.ValueString(), getenv("UNRENT_TOKEN"))
	switch {
	case token != "":
		c.Token = token
	case m.GitHubActions != nil:
		env := m.GitHubActions.Environment.ValueString()
		if org == "" || env == "" {
			resp.Diagnostics.AddAttributeError(path.Root("github_actions"), "GitHub Actions needs org and environment", "Set org (or UNRENT_ORG) and github_actions.environment: the exchange asks for a token of that organisation and environment.")
			return
		}
		exchange := func(ctx context.Context) (string, error) {
			t, _, err := client.GitHubActions(ctx, h, api, org, env, m.AllowInsecureHTTP.ValueBool(), getenv)
			return t, err
		}
		t, err := exchange(ctx)
		if err != nil {
			resp.Diagnostics.AddError("GitHub Actions token exchange failed", err.Error())
			return
		}
		c.Token, c.Refresh = t, exchange
	default:
		t, o, err := client.CLICredentials(api, getenv, time.Now())
		if err != nil {
			resp.Diagnostics.AddError("No Unrent token", "Set token (or UNRENT_TOKEN) to a personal token with the read and manage scopes (Settings → API tokens), use github_actions in a workflow, or sign in with `unrent login`. ("+err.Error()+")")
			return
		}
		c.Token = t
		if org == "" {
			c.Org = o
		}
	}
	me, err := c.Me(ctx)
	if err != nil {
		resp.Diagnostics.AddError("The Unrent API refused the token", err.Error())
		return
	}
	if c.Org != "" && c.Org != me.Org.ID {
		resp.Diagnostics.AddError("Wrong organisation", "The token belongs to "+me.Org.ID+", not "+c.Org+".")
		return
	}
	c.Org = me.Org.ID
	if !contains(me.Scopes, "manage") {
		tflog.Warn(ctx, "the token has no manage scope: plans and reads work, changes will be refused (insufficient_scope)")
	}
	resp.ResourceData = c
	resp.DataSourceData = c
	resp.EphemeralResourceData = c
	resp.ListResourceData, resp.ActionData = c, c // P22 F: export (provider_export.go)
}

func secureAPIOrigin(raw string, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("api_url must be an absolute origin")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && allowInsecure && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") {
		return nil
	}
	return fmt.Errorf("api_url must use HTTPS; literal loopback HTTP requires allow_insecure_http = true")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (p *unrentProvider) Resources(_ context.Context) []func() resource.Resource {
	// P22 A7: each resource with its identity (identity.go): the string attributes that name it, in import-id order.
	return []func() resource.Resource{
		withIdentity(newProjectResource, idAttrs("id"), nil),
		withIdentity(newProjectRoleResource, idAttrs("project_id", "user_id"), nil),
		withIdentity(newEnvironmentResource, idAttrs("name"), nil),
		withIdentity(newEnvironmentMigrationReview, idAttrs("environment", "migration_id", "id"), nil),
		withIdentity(newServiceResource, idAttrs("environment", "name"), nil),
		withIdentity(newDeploymentReconciliationResource, idAttrs("deployment_id"), nil),                    // one-shot fleet recovery, never rolls a release back on destroy
		withIdentity(newReleaseDecisionEvaluationResource, idAttrs("environment", "deployment_id"), nil),    // signed release-evidence evaluation
		withIdentity(newReleaseObservationResource, idAttrs("environment", "deployment_id"), nil),           // customer-signed release evidence intake
		withIdentity(newReleaseRehearsalResource, idAttrs("environment", "deployment_id", "id"), nil),       // managed, intent-bound release rehearsal
		withIdentity(newRehearsalScheduleResource, idAttrs("environment", "id"), nil),                       // M4 scheduled re-rehearsal of the live release
		withIdentity(newCustomerVexSubmissionResource, idAttrs("environment", "service"), nil),              // customer-signed OpenVEX intake
		withIdentity(newCodeFindingDecisionResource, idAttrs("environment", "service", "fingerprint"), nil), // audited source finding decision
		withIdentity(newServiceBaseSpecResource, idAttrs("project_id", "service"), nil),
		withIdentity(newServiceEnvResource, idAttrs("environment", "service"), nil),
		withIdentity(newCronResource, idAttrs("environment", "service", "name"), nil),
		withIdentity(newDatabaseResource, idAttrs("environment", "name"), nil),
		withIdentity(newDatabaseMigrationDraftResource, idAttrs("id"), nil),
		withIdentity(newDatabaseVolumeGrowthResource, idAttrs("environment", "database"), nil),
		withIdentity(newDatabaseZonalGrowthRequestResource, idAttrs("provider_kind", "environment", "database", "id", "idempotency_key"), nil),
		withIdentity(newDatabaseLinkResource, idAttrs("environment", "database", "service"), nil),
		withIdentity(newDatabasePoolerResource, idAttrs("environment", "database", "server_id", "upstream"), nil), // docs/postgres.md §13
		withIdentity(newDomainResource, idAttrs("host"), nil),
		withIdentity(newStorageTargetResource, idAttrs("server_id", "target_id"), nil),
		withIdentity(newDatabaseImportResource, idAttrs("environment", "database", "id"), nil), // docs/source-import.md
		withIdentity(newChannelResource, idAttrs("id"), nil),
		withIdentity(newStatusPageResource, idAttrs("id"), nil),
		withIdentity(newStatusComponentResource, idAttrs("id"), nil),
		// WP2.14: environments v2 (docs/environments-v2.md §7)
		withIdentity(newProtectionResource, idAttrs("environment"), nil),
		withIdentity(newVariablesResource, []idAttr{{name: "scope"}, {name: "project_id", optional: true}, {name: "environment", optional: true}}, variablesImportID),
		withIdentity(newBranchEnvsResource, idAttrs("project_id"), nil),
		withIdentity(newBranchEnvironmentLimitResource, idAttrs("id"), nil),
		withIdentity(newEnvTemplateResource, idAttrs("project_id", "id"), nil),
		// P21: sandboxes (docs/sandboxes.md §4)
		withIdentity(newSandboxSettingsResource, idAttrs("id"), nil),
		// P22 B: highly available Postgres and app volumes (docs/terraform-v2.md §3.B)
		withIdentity(newPostgresHAResource, idAttrs("environment", "name"), nil),
		withIdentity(newPostgresHARouterRepairResource, idAttrs("environment", "database"), nil),
		withIdentity(newPostgresHALinkResource, idAttrs("environment", "cluster", "service"), nil),
		withIdentity(newVolumeResource, idAttrs("environment", "name"), nil),
		withIdentity(newServiceVolumesResource, idAttrs("environment", "service"), nil),
		// P22 phase B (docs/terraform-v2.md §3.B): previews and template stacks
		withIdentity(newPreviewLimitsResource, idAttrs("id"), nil),
		withIdentity(newPreviewSettingsResource, idAttrs("environment", "service"), nil),
		withIdentity(newTemplateStackResource, idAttrs("environment", "name"), nil),
		// P22 B (docs/terraform-v2.md §3.B): shipping apps
		withIdentity(newDomainRulesResource, idAttrs("host"), nil),
		// P22 B: a repository service's build pipeline (docs/terraform-v2.md §3.B)
		withIdentity(newServiceBuildResource, idAttrs("environment", "service"), nil),
		// P22 B: private registries
		withIdentity(newRegistryHostResource, idAttrs("host"), nil),
		withIdentity(newRegistryCredentialResource, idAttrs("id"), nil),
		// P22 C: status
		withIdentity(newStatusMaintenanceResource, idAttrs("id"), nil),
		withIdentity(newStatusDomainResource, idAttrs("host"), nil),
		withIdentity(newStatusWebhookResource, idAttrs("id"), nil),
		// P22 C: scan gate and autopilot (docs/terraform-v2.md §3.C)
		withIdentity(newScanGateResource, idAttrs("environment"), nil),
		withIdentity(newAutopilotResource, idAttrs("environment"), nil),
		// P22 C: logs (docs/terraform-v2.md §3.C)
		withIdentity(newLogDrainResource, idAttrs("id"), nil),
		withIdentity(newLogSettingsResource, idAttrs("server_id"), nil),
		// P22 C: alerts (docs/terraform-v2.md §3.C)
		withIdentity(newAlertWebhookResource, idAttrs("id"), nil),
		withIdentity(newAlertMuteResource, idAttrs("id"), nil),
		// P22 C: secrets (docs/terraform-v2.md §3.C): secret managers
		withIdentity(newSecretSourceResource, idAttrs("name"), nil),
		// P22 C: ai-backup (docs/terraform-v2.md §3.C): AI providers, the backup recipient, off-site targets
		withIdentity(newAiProviderResource, idAttrs("provider_id"), nil),
		withIdentity(newAiBudgetResource, idAttrs("id"), nil),
		withIdentity(newBackupEncryptionResource, idAttrs("id"), nil),
		withIdentity(newOffsiteTargetResource, idAttrs("server_id", "target_id"), nil),
		// P22 D: ci-policy (docs/terraform-v2.md §3.D): CI links, the two-person rule, the organisation's job-signing key
		withIdentity(newCiLinkResource, idAttrs("id"), nil),
		withIdentity(newTwoPersonPolicyResource, idAttrs("id"), nil),
		withIdentity(newByokSignerResource, idAttrs("id"), nil),
		// P22 D: compliance (docs/terraform-v2.md §3.D): the program's declarative settings
		withIdentity(newComplianceSettingsResource, idAttrs("id"), nil),
		withIdentity(newComplianceControlResource, idAttrs("control"), nil),
		withIdentity(newComplianceExceptionResource, idAttrs("id"), nil),
		withIdentity(newComplianceChangeGateResource, idAttrs("environment"), nil),
		withIdentity(newComplianceCodeGateResource, idAttrs("environment"), nil),
		withIdentity(newComplianceResidencyResource, idAttrs("id"), nil),
		// P22 D: dns (docs/terraform-v2.md §3.D): DNS provider connections and ACME delegations
		withIdentity(newDnsConnectionResource, idAttrs("id"), nil),
		withIdentity(newAcmeDelegationResource, idAttrs("zone"), nil),
		// P22 D: members (docs/terraform-v2.md §3.D): members, invitations, SSO and SCIM
		withIdentity(newMemberResource, idAttrs("user_id"), nil),
		withIdentity(newAccessGrantResource, idAttrs("user_id", "id"), nil),                  // docs/members.md §4
		withIdentity(newPasskeyRevocationResource, idAttrs("user_id", "credential_id"), nil), // docs/members.md §6
		withIdentity(newInvitationResource, idAttrs("id"), nil),
		withIdentity(newSsoResource, idAttrs("id"), nil),
		withIdentity(newSsoConnectionResource, idAttrs("id"), nil),
		// P22 D: network (docs/terraform-v2.md §3.D): tunnels, public ports, ingress mode, the mesh and environment keys
		withIdentity(newTunnelResource, idAttrs("server_id"), nil),
		withIdentity(newPortResource, idAttrs("server_id"), nil),
		withIdentity(newIngressResource, idAttrs("server_id"), nil),
		withIdentity(newMeshResource, idAttrs("environment"), nil),
		// P22 E: server-settings (docs/terraform-v2.md §3.E)
		withIdentity(newServerSettingsResource, idAttrs("server_id"), nil),
		// P22 E: cloud (docs/terraform-v2.md §3.E): cloud connections and the servers Unrent creates through them
		withIdentity(newCloudConnectionResource, idAttrs("id"), nil),
		withIdentity(newCloudConnectionVerificationResource, idAttrs("connection_id"), nil),
		withIdentity(newCloudServerResource, idAttrs("id"), nil),
		// P22 gaps: seal-enroll (docs/terraform-v2.md §8): a sealed value without a key; an enrollment token for user_data
		withIdentity(newSealedValueResource, idAttrs("ciphertext"), nil),
		withIdentity(newEnrollmentTokenResource, idAttrs("id"), nil),
		// P22 gaps: server-update-policy (docs/terraform-v2.md §8): a server's overrides of the org's agent-release preferences
		withIdentity(newServerUpdatePolicyResource, idAttrs("server_id"), nil),
		// P22 E: a service's outbound source address on one server (docs/egress-addresses.md §7)
		withIdentity(newServiceEgressResource, idAttrs("environment", "service", "server_id"), nil),
		// docs/service-rules.md §9: which services of an environment may talk to each other
		withIdentity(newServiceRulesResource, idAttrs("environment"), nil),
	}
}

// EphemeralResources are opened on every run and never stored in the plan or the state (Terraform 1.10+, OpenTofu
// 1.11+): docs/terraform-v2.md Principle 3, short-lived credentials.
func (p *unrentProvider) EphemeralResources(_ context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		newDatabaseConnectionEphemeral, // P22 B
		newScimTokenEphemeral,          // P22 D: members (a SCIM token made on this machine)
		newEnrollmentTokenEphemeral,    // P22 E: server-settings
	}
}

func (p *unrentProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newServersDataSource,
		newReleasesDataSource,
		newProjectDataSource,
		newMembersDataSource,
		newMemberAccessDataSource, // docs/members.md §3–§6
		newEnvironmentsDataSource, // environments-v3 §2.5
		newSandboxesDataSource,    // P21
		// P22 A6 (docs/terraform-v2.md)
		newServicesDataSource,
		newDatabasesDataSource,
		newDeploymentsDataSource,
		newReleaseActivationsDataSource,
		newSourceSarifDataSource,
		newCustomerVexDataSource,
		newEnvironmentTemplatesDataSource,
		newTemplatesDataSource,
		newTemplateDataSource,
		newServiceConfigDataSource,
		newSharedConfigLinkDataSource,
		newSandboxDataSource,
		newSourceConnectionDataSource, // P22 B
		newCloudInventoryDataSource,
		newDatabaseControlPlaneDataSource,
		newDatabaseControlRecordDataSource,
		newDatabaseResidencyEvaluationDataSource,
		newDatabaseConnectionReconciliationDataSource,
		newDatabaseMigrationCutoverDataSource,
		newPostgresFailbackDataSource,
		newDatabaseRouteChangeDataSource,
		newDatabaseProviderVolumeGrowthDataSource,
		newEnvironmentMigrationDataSource,
		newDatabaseHAPlacementDataSource,
		newDatabaseReplicaDataSource,
		newDatabaseVolumeDataSource,
	}
}

// variablesImportID: project/<project_id> or environment/<name>, from an identity's scope and the matching attribute.
func variablesImportID(v map[string]string) string {
	if v["scope"] == "project" {
		return "project/" + v["project_id"]
	}
	return v["scope"] + "/" + v["environment"]
}
