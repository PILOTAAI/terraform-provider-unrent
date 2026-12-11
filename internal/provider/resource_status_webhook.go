package provider

// unrent_status_webhook is a signed webhook of the public status page. The URL
// often contains a credential and the signing secret authenticates deliveries,
// so both are write-only and are never returned by the API.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var statusWebhookIDRe = regexpMust(`^sub_[0-9a-f]{20}$`)

type statusWebhookResource struct{ base }

func newStatusWebhookResource() resource.Resource { return &statusWebhookResource{} }

type statusWebhookModel struct {
	ID             types.String `tfsdk:"id"`
	URLWO          types.String `tfsdk:"url_wo"`
	SecretWO       types.String `tfsdk:"secret_wo"`
	SecretsVersion types.String `tfsdk:"secrets_version"`
	URLDisplay     types.String `tfsdk:"url_display"`
	CreatedAt      types.Int64  `tfsdk:"created_at"`
}

type statusWebhookAPI struct {
	ID        string `json:"id"`
	URL       string `json:"url"`
	CreatedAt int64  `json:"created_at"`
}

func (r *statusWebhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_webhook"
}

func (r *statusWebhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A signed webhook that receives public status-page events. Every delivery carries an HMAC-SHA256 signature. The complete destination and signing secret are write-only (Terraform/OpenTofu ≥ 1.11), kept by Unrent only encrypted, and never returned. Change `secrets_version` to replace the webhook with new secret material. Needs an org admin.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`sub_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"url_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The destination (write-only): HTTPS on port 443 and a DNS name resolving only to public addresses.",
				Validators:          []validator.String{stringvalidator.RegexMatches(regexpMust(`^https://`), "an https:// URL"), stringvalidator.LengthAtMost(2048)},
			},
			"secret_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The caller-chosen HMAC signing secret: 32–256 printable non-space characters, at least 8 distinct.",
				Validators:          []validator.String{stringvalidator.RegexMatches(alertWebhookSecretRe, "32 to 256 printable characters without spaces")},
			},
			"secrets_version": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "Change this value whenever `url_wo` or `secret_wo` changes. The status webhook API intentionally has no in-place secret rotation, so this replaces it.",
			},
			"url_display": schema.StringAttribute{Computed: true, MarkdownDescription: "The masked destination Unrent shows."},
			"created_at":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Creation time in Unix milliseconds."},
		},
	}
}

func (r *statusWebhookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m statusWebhookModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.SecretWO) {
		return
	}
	distinct := map[rune]bool{}
	for _, c := range m.SecretWO.ValueString() {
		distinct[c] = true
	}
	if len(distinct) < 8 {
		resp.Diagnostics.AddAttributeError(path.Root("secret_wo"), "Weak signing secret", "The secret needs at least 8 distinct characters: use a random value.")
	}
}

func (r *statusWebhookResource) set(m *statusWebhookModel, a *statusWebhookAPI) {
	m.ID = types.StringValue(a.ID)
	m.URLDisplay = types.StringValue(a.URL)
	m.CreatedAt = types.Int64Value(a.CreatedAt)
	m.URLWO = types.StringNull()
	m.SecretWO = types.StringNull()
}

func (r *statusWebhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m statusWebhookModel
	var u, s types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("url_wo"), &u)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("secret_wo"), &s)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Webhook statusWebhookAPI `json:"webhook"`
	}
	if _, err := r.c.Do(ctx, client.OpCreateStatusWebhook, nil, map[string]any{"url": str(u), "secret": str(s)}, &out); err != nil {
		fail(&resp.Diagnostics, "Adding the status-page webhook failed", err)
		return
	}
	r.set(&m, &out.Webhook)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *statusWebhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m statusWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Webhook statusWebhookAPI `json:"webhook"`
	}
	err := r.c.Get(ctx, client.OpGetStatusWebhook, client.Params{"statuswebhook": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the status-page webhook failed", err)
		return
	}
	r.set(&m, &out.Webhook)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *statusWebhookResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {
}

func (r *statusWebhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m statusWebhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteStatusWebhook, client.Params{"statuswebhook": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the status-page webhook failed", err)
	}
}

func (r *statusWebhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !statusWebhookIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected sub_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
