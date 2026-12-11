package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_compliance_change_gate, an environment's production review gate (change
// control, docs/change-evidence.md): with `reviewed`, a deploy needs a reviewed and approved change, or an emergency
// deploy an approver signs with a passkey in the console. Turning it off in a production-tier environment opens a
// significant change to review (RSK-02). Free on every plan. Destroying it puts the default back (reviewed for
// production-tier environments once compliance scope is set, else off), with the same review when that turns it off.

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

type complianceChangeGateResource struct{ base }

func newComplianceChangeGateResource() resource.Resource { return &complianceChangeGateResource{} }

type complianceChangeGateModel struct {
	ID            types.String `tfsdk:"id"`
	Environment   types.String `tfsdk:"environment"`
	ChangeControl types.String `tfsdk:"change_control"`
}

// complianceChangeGateAPI is the ComplianceChangeGate component.
type complianceChangeGateAPI struct {
	Gate complianceChangeGateBody `json:"gate"`
}

// complianceChangeGateBody is the component itself (api_contract_test.go checks its fields).
type complianceChangeGateBody struct {
	Env           string `json:"env"`
	ChangeControl string `json:"change_control"`
	Source        string `json:"source"`
}

func (r *complianceChangeGateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compliance_change_gate"
}

func (r *complianceChangeGateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An environment's production review gate (change control; one per environment). With `reviewed`, a deploy needs a reviewed and approved change in the repository, or an emergency deploy that an approver signs with a passkey in the console. Turning it off in a production-tier environment opens a significant change to review (RSK-02). " +
			"Destroying it puts the default back: reviewed for production-tier environments once compliance scope is set (unrent_compliance_settings), else off. Needs an admin of the environment's project and the `manage` scope (never a CI token); free on every plan.",
		Attributes: map[string]schema.Attribute{
			"id":             schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment":    schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()}},
			"change_control": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("reviewed", "off")}, MarkdownDescription: "`reviewed` (the gate is on) or `off`."},
		},
	}
}

func (r *complianceChangeGateResource) params(env string) client.Params {
	return client.Params{"env": env}
}

func (r *complianceChangeGateResource) set(m *complianceChangeGateModel, a *complianceChangeGateAPI) {
	m.ID = types.StringValue(a.Gate.Env)
	m.Environment = types.StringValue(a.Gate.Env)
	m.ChangeControl = types.StringValue(a.Gate.ChangeControl)
}

func (r *complianceChangeGateResource) apply(ctx context.Context, m *complianceChangeGateModel) error {
	var out complianceChangeGateAPI
	if _, err := r.c.Do(ctx, client.OpSetComplianceChangeGate, r.params(m.Environment.ValueString()), map[string]any{"change_control": m.ChangeControl.ValueString()}, &out); err != nil {
		return err
	}
	r.set(m, &out)
	return nil
}

func (r *complianceChangeGateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m complianceChangeGateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the change gate failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceChangeGateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m complianceChangeGateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the change gate failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceChangeGateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m complianceChangeGateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env := m.Environment.ValueString()
	if env == "" {
		env = m.ID.ValueString() // after an import
	}
	var out complianceChangeGateAPI
	err := r.c.Get(ctx, client.OpGetComplianceChangeGate, r.params(env), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the change gate failed", err)
		return
	}
	r.set(&m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete puts the environment's default back.
func (r *complianceChangeGateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m complianceChangeGateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.c.Do(ctx, client.OpResetComplianceChangeGate, r.params(m.Environment.ValueString()), nil, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Putting the change gate's default back failed", err)
	}
}

func (r *complianceChangeGateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<environment>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
}
