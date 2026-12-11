package provider

// P22 C (docs/terraform-v2.md §3.C): unrent_alert_webhook, a signed webhook that receives the organisation's alerts
// (and, if asked, subprocessors.changed notices). The URL often carries a token (chat incoming webhooks) and the signing
// secret is what a receiver verifies x-unrent-signature with, so both are write-only: sent to the API over TLS, kept
// there only as AES-GCM ciphertext (docs/alerts.md §4), never in the plan, the state or a log, and never returned (the
// API shows the URL masked). The console has Unrent generate the secret and shows it once; through the API the caller
// chooses it, so the configuration (or the secret manager it comes from) is the only place it exists in clear. Nothing
// is sealed to servers: the control plane signs and sends deliveries, not an agent. No job, no approval.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	alertWebhookIDRe     = regexpMust(`^whk_[0-9a-f]{20}$`)
	alertWebhookSecretRe = regexpMust(`^[\x21-\x7e]{32,256}$`)
)

// alertWebhookAPI is the AlertWebhook component (never the URL in full or the secret).
type alertWebhookAPI struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	Alerts        bool   `json:"alerts"`
	Subprocessors bool   `json:"subprocessors"`
}

type alertWebhookOut struct {
	Webhook alertWebhookAPI `json:"webhook"`
}

type alertWebhookResource struct{ base }

func newAlertWebhookResource() resource.Resource { return &alertWebhookResource{} }

type alertWebhookModel struct {
	ID             types.String `tfsdk:"id"`
	URLWO          types.String `tfsdk:"url_wo"`
	SecretWO       types.String `tfsdk:"secret_wo"`
	SecretsVersion types.String `tfsdk:"secrets_version"`
	Alerts         types.Bool   `tfsdk:"alerts"`
	Subprocessors  types.Bool   `tfsdk:"subprocessors"`
	URLDisplay     types.String `tfsdk:"url_display"`
}

func (r *alertWebhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_webhook"
}

func (r *alertWebhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A signed webhook that receives the organisation's alert notifications (fired, acknowledged, resolved, …; the alert rules themselves are fixed by design), and optionally `subprocessors.changed` notices. Every delivery carries `x-unrent-signature: sha256=<hex HMAC-SHA256(secret, raw body)>`. The URL and the signing secret are write-only (Terraform/OpenTofu ≥ 1.11): kept by Unrent only encrypted, never in the plan or the state, never returned. Every change sends both again, in place (the id stays); change `secrets_version` to send a new URL or secret. At most 10 per organisation. Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`whk_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"url_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The destination (write-only): `https://` on port 443, a DNS name that resolves only to public addresses (checked when it is sent and before every delivery; redirects are never followed).",
				Validators:          []validator.String{stringvalidator.RegexMatches(regexpMust(`^https://`), "an https:// URL"), stringvalidator.LengthAtMost(2048)},
			},
			"secret_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The signing secret (write-only): 32 to 256 printable characters without spaces, at least 8 of them distinct. Give the receiver the same value, e.g. from your secret manager or an ephemeral `random_password`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(alertWebhookSecretRe, "32 to 256 printable characters without spaces")},
			},
			"secrets_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `url_wo` or `secret_wo` (any other change sends them too). After an import, set it so the configuration's URL and secret replace the ones Unrent holds."},
			"alerts": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Takes alert notifications (default `true`).",
			},
			"subprocessors": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Takes `subprocessors.changed` notices (default `false`). A webhook takes at least one of the two.",
			},
			"url_display": schema.StringAttribute{Computed: true, MarkdownDescription: "The destination as Unrent shows it: its origin and the last 4 characters of its path."},
		},
	}
}

func (r *alertWebhookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m alertWebhookModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(m.Alerts) && known(m.Subprocessors) && !m.Alerts.ValueBool() && !m.Subprocessors.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("alerts"), "A webhook takes at least one event", "Set alerts or subprocessors to true, or remove the webhook to stop every delivery.")
	}
	if known(m.SecretWO) {
		distinct := map[rune]bool{}
		for _, c := range m.SecretWO.ValueString() {
			distinct[c] = true
		}
		if len(distinct) < 8 {
			resp.Diagnostics.AddAttributeError(path.Root("secret_wo"), "Weak signing secret", "The secret needs at least 8 distinct characters: use a random value.")
		}
	}
}

func (r *alertWebhookResource) set(m *alertWebhookModel, w *alertWebhookAPI) {
	m.ID = types.StringValue(w.ID)
	m.Alerts = types.BoolValue(w.Alerts)
	m.Subprocessors = types.BoolValue(w.Subprocessors)
	m.URLDisplay = types.StringValue(w.URL)
	m.URLWO = types.StringNull()
	m.SecretWO = types.StringNull()
}

func (r *alertWebhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m alertWebhookModel
	var u, s types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("url_wo"), &u)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("secret_wo"), &s)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out alertWebhookOut
	body := map[string]any{"url": str(u), "secret": str(s), "alerts": m.Alerts.ValueBool(), "subprocessors": m.Subprocessors.ValueBool()}
	if _, err := r.c.Do(ctx, client.OpCreateAlertWebhook, nil, body, &out); err != nil {
		fail(&resp.Diagnostics, "Adding the alert webhook failed", err)
		return
	}
	r.set(&m, &out.Webhook)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *alertWebhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m alertWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out alertWebhookOut
	err := r.c.Get(ctx, client.OpGetAlertWebhook, client.Params{"webhook": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the alert webhook failed", err)
		return
	}
	r.set(&m, &out.Webhook)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *alertWebhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m alertWebhookModel
	var u, s types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("url_wo"), &u)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("secret_wo"), &s)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Every change sends the URL and the secret again: neither is in the state to compare, and the API never returns them.
	var out alertWebhookOut
	body := map[string]any{"url": str(u), "secret": str(s), "alerts": m.Alerts.ValueBool(), "subprocessors": m.Subprocessors.ValueBool()}
	if _, err := r.c.Do(ctx, client.OpUpdateAlertWebhook, client.Params{"webhook": m.ID.ValueString()}, body, &out); err != nil {
		fail(&resp.Diagnostics, "Changing the alert webhook failed", err)
		return
	}
	r.set(&m, &out.Webhook)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *alertWebhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m alertWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteAlertWebhook, client.Params{"webhook": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the alert webhook failed", err)
	}
}

func (r *alertWebhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !alertWebhookIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected whk_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
