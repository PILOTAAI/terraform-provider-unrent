package provider

// P22 C (docs/terraform-v2.md §3.C): the organisation's AI token budget (one per organisation), what every AI provider
// shares: the month's tokens and the most one call may use (src/ai.ts LIMITS and DEFAULTS). Destroying it puts the
// defaults back.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// src/ai.ts DEFAULTS: what a destroy puts back.
const (
	aiBudgetMonthlyDefault = 2_000_000
	aiBudgetPerCallDefault = 60_000
)

type aiBudgetResource struct{ base }

func newAiBudgetResource() resource.Resource { return &aiBudgetResource{} }

type aiBudgetModel struct {
	ID            types.String `tfsdk:"id"`
	MonthlyTokens types.Int64  `tfsdk:"monthly_limit"`
	PerCallTokens types.Int64  `tfsdk:"per_call_limit"`
}

func (r *aiBudgetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_budget"
}

func (r *aiBudgetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's AI token budget (one per organisation), shared by every `unrent_ai_provider`: Ask AI is refused once the month's tokens are used, and one call may use at most `per_call_limit` tokens. Needs an org admin. Destroying it puts the defaults back (2,000,000 a month, 60,000 a call).",
		Attributes: map[string]schema.Attribute{
			"id":             schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"monthly_limit":  schema.Int64Attribute{Required: true, MarkdownDescription: "Tokens a month, 10,000–1,000,000,000.", Validators: []validator.Int64{int64validator.Between(10_000, 1_000_000_000)}},
			"per_call_limit": schema.Int64Attribute{Required: true, MarkdownDescription: "Tokens one call may use, 4,000–200,000 (at most monthly_limit).", Validators: []validator.Int64{int64validator.Between(4_000, 200_000)}},
		},
	}
}

func (r *aiBudgetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m aiBudgetModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.MonthlyTokens.IsUnknown() || m.PerCallTokens.IsUnknown() || m.MonthlyTokens.IsNull() || m.PerCallTokens.IsNull() {
		return
	}
	if m.PerCallTokens.ValueInt64() > m.MonthlyTokens.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("per_call_limit"), "One call cannot use more than the month", "per_call_limit must be at most monthly_limit.")
	}
}

func (r *aiBudgetResource) set(m *aiBudgetModel, s *aiSettingsAPI) {
	m.ID = types.StringValue(r.c.Org + "/ai-budget")
	m.MonthlyTokens = types.Int64Value(s.Budget.MonthlyTokens)
	m.PerCallTokens = types.Int64Value(s.Budget.PerCallTokens)
}

func (r *aiBudgetResource) put(ctx context.Context, m *aiBudgetModel, monthly, perCall int64) error {
	var out aiSettingsAPI
	if _, err := r.c.Do(ctx, client.OpSetAiBudget, nil, map[string]any{"monthly_tokens": monthly, "per_call_tokens": perCall}, &out); err != nil {
		return err
	}
	if m != nil {
		r.set(m, &out)
	}
	return nil
}

func (r *aiBudgetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m aiBudgetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, m.MonthlyTokens.ValueInt64(), m.PerCallTokens.ValueInt64()); err != nil {
		fail(&resp.Diagnostics, "Setting the AI budget failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *aiBudgetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m aiBudgetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, m.MonthlyTokens.ValueInt64(), m.PerCallTokens.ValueInt64()); err != nil {
		fail(&resp.Diagnostics, "Changing the AI budget failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *aiBudgetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m aiBudgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := aiSettings(ctx, r.c)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the AI budget failed", err)
		return
	}
	r.set(&m, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete puts the default budget back.
func (r *aiBudgetResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.put(ctx, nil, aiBudgetMonthlyDefault, aiBudgetPerCallDefault); err != nil {
		fail(&resp.Diagnostics, "Putting the default AI budget back failed", err)
	}
}

func (r *aiBudgetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
