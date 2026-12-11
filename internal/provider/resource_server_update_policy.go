package provider

// P22 gaps: server-update-policy (docs/terraform-v2.md §8, docs/platform-rollouts.md §4.1): one server's overrides of
// the organisation's agent-release preferences: the release channel, the deferral, and whether Unrent's staged
// platform rollout updates it automatically at all. A resource of its own rather than a block of
// unrent_server_settings: these are the org owner's (as the organisation's own preferences), issue no job and need no
// passkey, and destroying this resource gives the server back to the organisation's preferences, whereas
// unrent_server_settings is an admin's, runs policy jobs held for passkeys, and changes nothing on destroy.
// A preference only decides when the rollout reaches the server: it never makes an update happen and never lifts a
// halt, the kill switch or the agent's own signature checks.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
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

// serverUpdatePolicyAPI is getServerUpdatePolicy's answer (the ServerUpdatePolicy component).
type serverUpdatePolicyAPI struct {
	AgentID string `json:"agent_id"`
	Policy  struct {
		Channel   *string `json:"channel"`
		DeferDays *int64  `json:"defer_days"`
		Automatic bool    `json:"automatic"`
	} `json:"policy"`
	Org struct {
		Channel   string `json:"channel"`
		DeferDays int64  `json:"defer_days"`
	} `json:"org"`
	Effective struct {
		Channel   string `json:"channel"`
		DeferDays int64  `json:"defer_days"`
		Automatic bool   `json:"automatic"`
	} `json:"effective"`
}

type serverUpdatePolicyModel struct {
	ID                 types.String `tfsdk:"id"`
	ServerID           types.String `tfsdk:"server_id"`
	Channel            types.String `tfsdk:"channel"`
	DeferDays          types.Int64  `tfsdk:"defer_days"`
	Automatic          types.Bool   `tfsdk:"automatic"`
	EffectiveChannel   types.String `tfsdk:"effective_channel"`
	EffectiveDeferDays types.Int64  `tfsdk:"effective_defer_days"`
}

type serverUpdatePolicyResource struct{ base }

func newServerUpdatePolicyResource() resource.Resource { return &serverUpdatePolicyResource{} }

var _ resource.ResourceWithValidateConfig = (*serverUpdatePolicyResource)(nil)

func (r *serverUpdatePolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_update_policy"
}

func (r *serverUpdatePolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One server's agent-update preferences, overriding the organisation's (Servers → Agent releases in the console): the release channel, the deferral, and whether Unrent's staged platform rollout updates it automatically. " +
			"An attribute left out follows the organisation. With `automatic = false` the rollout never updates the server: it updates only when someone asks (Update on its page, Update all servers, `unrent server update`). " +
			"A preference only decides when the rollout reaches the server: it never makes an update happen and never lifts a halt, the kill switch or the agent's own signature checks. " +
			"Needs the organisation's **owner** (as the organisation's own preferences) and the `manage` scope; no job and no passkey. Destroying this resource gives the server back to the organisation's preferences.",
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()}},
			"channel": schema.StringAttribute{
				Optional: true, Validators: []validator.String{stringvalidator.OneOf("stable", "beta")},
				MarkdownDescription: "`stable` (updates once the rollout's stage covers the server, plus the deferral) or `beta` (as soon as a rollout starts). Unset: the organisation's channel.",
			},
			"defer_days": schema.Int64Attribute{
				Optional: true, Validators: []validator.Int64{int64validator.Between(0, 14)},
				MarkdownDescription: "Days after the server's rollout stage began before it updates (stable only: the beta channel cannot defer). Unset: the organisation's deferral.",
			},
			"automatic": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "`false` opts the server out of the platform rollout: it updates only when someone asks. Default `true`.",
			},
			"effective_channel":    schema.StringAttribute{Computed: true, MarkdownDescription: "The channel the rollout applies to this server (its own, else the organisation's)."},
			"effective_defer_days": schema.Int64Attribute{Computed: true, MarkdownDescription: "The deferral the rollout applies to this server (always 0 on the beta channel)."},
		},
	}
}

// ValidateConfig refuses at plan time what the API refuses: the beta channel takes releases first, so it cannot defer.
func (r *serverUpdatePolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m serverUpdatePolicyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Channel.ValueString() == "beta" && !m.DeferDays.IsNull() && !m.DeferDays.IsUnknown() && m.DeferDays.ValueInt64() > 0 {
		resp.Diagnostics.AddAttributeError(path.Root("defer_days"), "The beta channel cannot defer", "The beta channel takes releases first: leave defer_days unset (or 0) with channel = \"beta\".")
	}
}

func serverUpdatePolicyBody(m *serverUpdatePolicyModel) map[string]any {
	b := map[string]any{"channel": nil, "defer_days": nil, "automatic": true}
	if !m.Channel.IsNull() && !m.Channel.IsUnknown() {
		b["channel"] = m.Channel.ValueString()
	}
	if !m.DeferDays.IsNull() && !m.DeferDays.IsUnknown() {
		b["defer_days"] = m.DeferDays.ValueInt64()
	}
	if !m.Automatic.IsNull() && !m.Automatic.IsUnknown() {
		b["automatic"] = m.Automatic.ValueBool()
	}
	return b
}

func setServerUpdatePolicy(m *serverUpdatePolicyModel, v *serverUpdatePolicyAPI) {
	m.ID = types.StringValue(v.AgentID)
	m.ServerID = types.StringValue(v.AgentID)
	m.Channel = types.StringPointerValue(v.Policy.Channel)
	m.DeferDays = types.Int64PointerValue(v.Policy.DeferDays)
	m.Automatic = types.BoolValue(v.Policy.Automatic)
	m.EffectiveChannel = types.StringValue(v.Effective.Channel)
	m.EffectiveDeferDays = types.Int64Value(v.Effective.DeferDays)
}

func (r *serverUpdatePolicyResource) put(ctx context.Context, m *serverUpdatePolicyModel) error {
	var v serverUpdatePolicyAPI
	if _, err := r.c.Do(ctx, client.OpSetServerUpdatePolicy, client.Params{"agent": m.ServerID.ValueString()}, serverUpdatePolicyBody(m), &v); err != nil {
		return err
	}
	setServerUpdatePolicy(m, &v)
	return nil
}

func (r *serverUpdatePolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serverUpdatePolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the server's update preferences failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serverUpdatePolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m serverUpdatePolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the server's update preferences failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serverUpdatePolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serverUpdatePolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var v serverUpdatePolicyAPI
	err := r.c.Get(ctx, client.OpGetServerUpdatePolicy, client.Params{"agent": m.ServerID.ValueString()}, nil, &v)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the server's update preferences failed", err)
		return
	}
	setServerUpdatePolicy(&m, &v)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete gives the server back to the organisation's preferences (every field null, automatic again). A server that
// is gone already has nothing to give back.
func (r *serverUpdatePolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serverUpdatePolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpSetServerUpdatePolicy, client.Params{"agent": m.ServerID.ValueString()}, map[string]any{"channel": nil, "defer_days": nil, "automatic": true}, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Giving the server back to the organisation's update preferences failed", err)
	}
}

func (r *serverUpdatePolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<server_id>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
}
