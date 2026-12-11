package provider

// unrent_branch_environment_limit is the organisation-wide ceiling for open
// branch environments. It is separate from unrent_branch_environments because
// those rules belong to one project while this value applies to every project.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

const branchEnvironmentDefaultMaxOpen int64 = 20

type branchEnvironmentLimitResource struct{ base }

func newBranchEnvironmentLimitResource() resource.Resource { return &branchEnvironmentLimitResource{} }

type branchEnvironmentLimitModel struct {
	ID         types.String `tfsdk:"id"`
	MaxOpen    types.Int64  `tfsdk:"max_open"`
	PerProject types.Int64  `tfsdk:"per_project"`
}

type branchEnvironmentLimitAPI struct {
	MaxOpen    int64 `json:"max_open"`
	PerProject int64 `json:"per_project"`
}

func (r *branchEnvironmentLimitResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_branch_environment_limit"
}

func (r *branchEnvironmentLimitResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation-wide limit of open branch environments. It applies across every project; each project also has the fixed `per_project` ceiling. Existing environments keep running when the limit is lowered. Destroying this resource restores the default of 20. Needs an org admin and the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"max_open": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(branchEnvironmentDefaultMaxOpen),
				MarkdownDescription: "Open branch environments across the organisation (0 disables new ones; maximum 100).",
				Validators:          []validator.Int64{int64validator.Between(0, 100)},
			},
			"per_project": schema.Int64Attribute{Computed: true, MarkdownDescription: "The platform's fixed per-project ceiling."},
		},
	}
}

func (r *branchEnvironmentLimitResource) set(m *branchEnvironmentLimitModel, a *branchEnvironmentLimitAPI) {
	m.ID = types.StringValue("branch-environment-limit")
	m.MaxOpen = types.Int64Value(a.MaxOpen)
	m.PerProject = types.Int64Value(a.PerProject)
}

func (r *branchEnvironmentLimitResource) put(ctx context.Context, m *branchEnvironmentLimitModel, maxOpen int64) error {
	var out struct {
		Limits branchEnvironmentLimitAPI `json:"limits"`
	}
	if _, err := r.c.Do(ctx, client.OpSetBranchEnvironmentLimit, nil, map[string]any{"max_open": maxOpen}, &out); err != nil {
		return err
	}
	r.set(m, &out.Limits)
	return nil
}

func (r *branchEnvironmentLimitResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m branchEnvironmentLimitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, m.MaxOpen.ValueInt64()); err != nil {
		fail(&resp.Diagnostics, "Setting the branch-environment limit failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *branchEnvironmentLimitResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m branchEnvironmentLimitModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Limits branchEnvironmentLimitAPI `json:"limits"`
	}
	if err := r.c.Get(ctx, client.OpGetBranchEnvironmentLimit, nil, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading the branch-environment limit failed", err)
		return
	}
	r.set(&m, &out.Limits)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *branchEnvironmentLimitResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m branchEnvironmentLimitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, m.MaxOpen.ValueInt64()); err != nil {
		fail(&resp.Diagnostics, "Changing the branch-environment limit failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *branchEnvironmentLimitResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m branchEnvironmentLimitModel
	if err := r.put(ctx, &m, branchEnvironmentDefaultMaxOpen); err != nil {
		fail(&resp.Diagnostics, "Restoring the default branch-environment limit failed", err)
	}
}

func (r *branchEnvironmentLimitResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	want := "branch-environment-limit"
	if req.ID != want {
		resp.Diagnostics.AddError("Invalid import id", "expected "+want)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
