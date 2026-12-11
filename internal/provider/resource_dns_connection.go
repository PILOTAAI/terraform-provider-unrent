package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_dns_connection, one zone connected through a DNS provider of Unrent's
// registry (Cloudflare, Route 53, Google Cloud DNS, Azure DNS, DigitalOcean, Hetzner, …), so Unrent creates a domain's
// records (unrent_domain.dns_connection_id) and gets wildcard certificates by DNS-01 there. The provider's fields go in
// credential_wo, write-only: sent to the API over TLS in the one request that adds the connection (the console sends
// them the same way), verified against the provider's API, then sealed by the control plane (envelope encryption) and
// never returned, never in the plan or the state. The control plane, not a server, calls the DNS provider, so nothing
// is sealed to a server. A connection has no update in the console: a new credential is a new connection
// (credential_version). Adding one is the org admin's; no job, no passkey.
//
// Keyless (federated) providers (Google Cloud DNS, Azure DNS) store no secret: the first apply answers the one-time
// setup to run in your cloud (the provider prints it); with federated_connection_id set to the id it names, the next
// apply completes the connection, as the console's second step does.

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	dnsConnectionIDRe       = regexpMust(`^dnc_[0-9a-f]{20}$`)
	dnsConnectionProviderRe = regexpMust(`^[a-z][a-z0-9]{1,30}$`)
	dnsConnectionFieldRe    = regexpMust(`^[a-z][a-z0-9_]{0,40}$`)
)

// dnsConnectionAPI is the DnsConnection component (never the credential).
type dnsConnectionAPI struct {
	ID         string  `json:"id"`
	Provider   string  `json:"provider"`
	Label      string  `json:"label"`
	AuthMethod string  `json:"auth_method"`
	Zone       string  `json:"zone"`
	ZoneID     string  `json:"zone_id"`
	AccountID  *string `json:"account_id"`
	Last4      string  `json:"last4"`
	Project    *struct {
		OtherZones *int64 `json:"other_zones"`
		Servers    *int64 `json:"servers"`
	} `json:"project"`
}

// dnsConnectionPendingAPI is the DnsConnectionPending component: a keyless provider's one-time setup.
type dnsConnectionPendingAPI struct {
	ConnectionID string `json:"connection_id"`
	Provider     string `json:"provider"`
	Issuer       string `json:"issuer"`
	Subject      string `json:"subject"`
	Audience     string `json:"audience"`
	Steps        []struct {
		Title   string `json:"title"`
		Command string `json:"command"`
		Text    string `json:"text"`
	} `json:"steps"`
}

type dnsConnectionResource struct{ base }

func newDnsConnectionResource() resource.Resource { return &dnsConnectionResource{} }

type dnsConnectionModel struct {
	ID                      types.String `tfsdk:"id"`
	DNSProvider             types.String `tfsdk:"dns_provider"`
	ZoneID                  types.String `tfsdk:"zone_id"`
	CredentialWO            types.Map    `tfsdk:"credential_wo"`
	CredentialVersion       types.String `tfsdk:"credential_version"`
	AcknowledgeProjectScope types.Bool   `tfsdk:"acknowledge_project_scope"`
	FederatedConnectionID   types.String `tfsdk:"federated_connection_id"`
	Zone                    types.String `tfsdk:"zone"`
	Label                   types.String `tfsdk:"label"`
	AuthMethod              types.String `tfsdk:"auth_method"`
	AccountID               types.String `tfsdk:"account_id"`
	Last4                   types.String `tfsdk:"last4"`
	ProjectWide             types.Bool   `tfsdk:"project_wide"`
}

func (r *dnsConnectionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_connection"
}

func (r *dnsConnectionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A DNS provider connection: one zone, through a provider of Unrent's registry, so Unrent creates a domain's records (`unrent_domain.dns_connection_id`) and obtains wildcard certificates by DNS-01 there. The credential is verified against the provider's API to reach exactly that zone (Unrent then refuses any change outside it), sealed by the control plane and never returned: `credential_wo` is write-only (Terraform/OpenTofu ≥ 1.11), never in the plan or the state. A connection cannot be changed in place: a new credential (`credential_version`), provider or zone replaces it. Keyless providers (`gcloud`, `azure`) store no secret: the first apply prints the one-time setup to run in your cloud and the connection id; set `federated_connection_id` to it and apply again. Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`dnc_…`", PlanModifiers: keep},
			"dns_provider": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "The registry id: `cloudflare`, `route53`, `gcloud`, `azure`, `digitalocean`, `hetzner`, `vultr`, `linode`, `scaleway`, `ovh`, `porkbun`, `gandi`, `dnsimple` or `desec`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(dnsConnectionProviderRe, "a provider id such as cloudflare")},
			},
			"zone_id": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "The zone as the provider names it: Cloudflare's zone ID, Route 53's hosted zone ID, Cloud DNS's managed zone name; the domain name for most others.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 253)},
			},
			"credential_wo": schema.MapAttribute{
				ElementType: types.StringType, Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The provider's other fields, write-only, by the names the console's form uses: `token` (Cloudflare, DigitalOcean, Hetzner, Vultr, Linode, Scaleway, Gandi, DNSimple, deSEC); `access_key_id` and `secret_access_key` (Route 53); `endpoint`, `application_key`, `application_secret` and `consumer_key` (OVHcloud); `api_key` and `secret_api_key` (Porkbun); `project_id` and `project_number` (Google Cloud DNS, keyless); `tenant_id`, `subscription_id`, `resource_group` and optionally `client_id` (Azure DNS, keyless). Sent only when the connection is added.",
				Validators:          []validator.Map{dnsConnectionFieldsValidator{}},
			},
			"credential_version": schema.StringAttribute{
				Optional: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
					// After an import the state has none: recording the configuration's value replaces nothing.
					resp.RequiresReplace = !req.StateValue.IsNull()
				}, "A new credential is a new connection.", "A new credential is a new connection.")},
				MarkdownDescription: "Change it to connect again with a new `credential_wo` (the connection is replaced: Unrent stores no credential it has not just verified). After an import, setting it replaces nothing.",
			},
			"acknowledge_project_scope": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "The credential reaches more than this zone (a whole project or account, e.g. DigitalOcean or Hetzner tokens): store it anyway. Without it such a credential is refused with what else it reaches. Read that first; a credential scoped to this zone is safer.",
			},
			"federated_connection_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Keyless providers: the `dnc_…` id the first apply printed with the one-time setup, once that setup has run in your cloud (within 7 days).",
				Validators:          []validator.String{stringvalidator.RegexMatches(dnsConnectionIDRe, "dnc_ and 20 hex characters")},
			},
			"zone":         schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The zone the credential was verified to reach, e.g. `example.com`."},
			"label":        schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"auth_method":  schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`token` or `federated` (keyless)."},
			"account_id":   schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"last4":        schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The last four characters of the secret, to recognise it (empty for a keyless connection)."},
			"project_wide": schema.BoolAttribute{Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The credential reaches more than this zone (acknowledged when it was added)."},
		},
	}
}

// dnsConnectionFieldsValidator checks credential_wo's keys at plan time with the API's pattern.
type dnsConnectionFieldsValidator struct{}

func (dnsConnectionFieldsValidator) Description(context.Context) string {
	return "field names in lower case; not zone_id, provider, connection_id or acknowledge_project_scope"
}
func (v dnsConnectionFieldsValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (dnsConnectionFieldsValidator) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for k := range req.ConfigValue.Elements() {
		switch {
		case k == "zone_id" || k == "provider" || k == "connection_id" || k == "acknowledge_project_scope":
			resp.Diagnostics.AddAttributeError(req.Path, "Not a credential field", fmt.Sprintf("%s is an attribute of its own (zone_id, dns_provider, federated_connection_id, acknowledge_project_scope).", k))
		case !dnsConnectionFieldRe.MatchString(k):
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid credential field", fmt.Sprintf("%q: field names are lower case letters, digits and _, as the console names them (token, access_key_id, …).", k))
		}
	}
}

func (r *dnsConnectionResource) set(m *dnsConnectionModel, c *dnsConnectionAPI) {
	m.ID = types.StringValue(c.ID)
	m.DNSProvider = types.StringValue(c.Provider)
	// The API normalises the zone id (lower case, no final dot): keep the configuration's spelling when it is the same.
	if !strings.EqualFold(strings.TrimSuffix(str(m.ZoneID), "."), c.ZoneID) {
		m.ZoneID = types.StringValue(c.ZoneID)
	}
	m.Zone = types.StringValue(c.Zone)
	m.Label = types.StringValue(c.Label)
	m.AuthMethod = types.StringValue(c.AuthMethod)
	m.AccountID = nullStr(c.AccountID)
	m.Last4 = types.StringValue(c.Last4)
	m.ProjectWide = types.BoolValue(c.Project != nil)
	m.CredentialWO = types.MapNull(types.StringType)
}

// dnsConnectionSetupText renders a keyless provider's one-time setup for the error that stops the first apply.
func dnsConnectionSetupText(p *dnsConnectionPendingAPI) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s connects without a stored secret: your cloud trusts Unrent's OIDC issuer for this connection only.\n", p.Provider)
	fmt.Fprintf(&b, "Issuer %s, subject %s", p.Issuer, p.Subject)
	if p.Audience != "" {
		fmt.Fprintf(&b, ", audience %s", p.Audience)
	}
	b.WriteString(".\n\nRun this once in your cloud:\n")
	for i, s := range p.Steps {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, s.Title)
		if s.Text != "" {
			b.WriteString("   " + s.Text + "\n")
		}
		if s.Command != "" {
			b.WriteString("   " + strings.ReplaceAll(s.Command, "\n", "\n   ") + "\n")
		}
	}
	fmt.Fprintf(&b, "\nThen set federated_connection_id = %q on this resource and apply again (within 7 days).", p.ConnectionID)
	return b.String()
}

func (r *dnsConnectionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m dnsConnectionModel
	var cred types.Map
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credential_wo"), &cred)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fields := map[string]string{}
	if !cred.IsNull() && !cred.IsUnknown() {
		resp.Diagnostics.Append(cred.ElementsAs(ctx, &fields, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	body := map[string]any{"provider": m.DNSProvider.ValueString(), "zone_id": m.ZoneID.ValueString(), "credential": fields}
	if m.AcknowledgeProjectScope.ValueBool() {
		body["acknowledge_project_scope"] = true
	}
	if known(m.FederatedConnectionID) {
		body["connection_id"] = m.FederatedConnectionID.ValueString()
	}
	var out struct {
		Connection *dnsConnectionAPI        `json:"connection"`
		Pending    *dnsConnectionPendingAPI `json:"pending"`
	}
	if _, err := r.c.Do(ctx, client.OpCreateDnsConnection, nil, body, &out); err != nil {
		if strings.Contains(err.Error(), "project_wide_token") {
			resp.Diagnostics.AddAttributeError(path.Root("acknowledge_project_scope"), "The credential reaches more than this zone", err.Error()+"\n\nUse a credential scoped to this zone, or set acknowledge_project_scope = true once you accept what it reaches.")
			return
		}
		fail(&resp.Diagnostics, "Connecting the zone failed", err)
		return
	}
	if out.Pending != nil {
		resp.Diagnostics.AddAttributeError(path.Root("federated_connection_id"), "One-time setup needed in your cloud", dnsConnectionSetupText(out.Pending))
		return
	}
	if out.Connection == nil {
		resp.Diagnostics.AddError("Connecting the zone failed", "the API answered without the connection")
		return
	}
	r.set(&m, out.Connection)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *dnsConnectionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m dnsConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Connection dnsConnectionAPI `json:"connection"`
	}
	err := r.c.Get(ctx, client.OpGetDnsConnection, client.Params{"dnsconn": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the DNS connection failed", err)
		return
	}
	r.set(&m, &out.Connection)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update records what changes nothing at Unrent: acknowledge_project_scope, federated_connection_id, or a
// credential_version set after an import. Everything else replaces the connection.
func (r *dnsConnectionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state dnsConnectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.AcknowledgeProjectScope = plan.AcknowledgeProjectScope
	state.FederatedConnectionID = plan.FederatedConnectionID
	state.CredentialVersion = plan.CredentialVersion
	state.CredentialWO = types.MapNull(types.StringType)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dnsConnectionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m dnsConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteDnsConnection, client.Params{"dnsconn": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the DNS connection failed", err)
	}
}

func (r *dnsConnectionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !dnsConnectionIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected dnc_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
