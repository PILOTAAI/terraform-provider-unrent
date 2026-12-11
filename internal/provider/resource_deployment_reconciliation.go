package provider

// A one-shot, auditable request to resume a partial fleet rollout or reconcile a lost single-service activation. Destroy forgets the request; it never rolls back
// a release. The API verifies signed runtime evidence and makes retries safe after a lost response.

import (
	"context"
	"strings"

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

type deploymentReconciliationResource struct{ base }
type deploymentReconciliationModel struct {
	ID           types.String `tfsdk:"id"`
	DeploymentID types.String `tfsdk:"deployment_id"`
	State        types.String `tfsdk:"state"`
	RolloutState types.String `tfsdk:"rollout_state"`
}
type deploymentReconciliationResponse struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Rollout struct {
		State string `json:"state"`
	} `json:"rollout"`
}

func newDeploymentReconciliationResource() resource.Resource {
	return &deploymentReconciliationResource{}
}
func (r *deploymentReconciliationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_deployment_reconciliation"
}
func (r *deploymentReconciliationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One-shot request to resume a partial image rollout, or record a single-service activation whose acknowledgement was lost. Rollouts require fresh trusted runtime reports for every changed placement; a lost activation requires its verified late receipt and a newer trusted runtime report matching the frozen intent. No job is replayed. Needs an organisation admin and the `deploy` scope. Destroy only forgets this request; it never changes or rolls back the release.",
		Attributes: map[string]schema.Attribute{
			"id":            schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"deployment_id": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{stringvalidator.RegexMatches(deploymentRe, "a deployment id (dep_…)")}},
			"state":         schema.StringAttribute{Computed: true, MarkdownDescription: "Deployment state after the reconciliation request."},
			"rollout_state": schema.StringAttribute{Computed: true, MarkdownDescription: "Fleet rollout state after reconciliation; `not_applicable` for a single-service lost-acknowledgement reconciliation."},
		},
	}
}

var deploymentRe = regexpMust(`^dep_[0-9a-f]{20}$`)

func (m *deploymentReconciliationModel) set(out deploymentReconciliationResponse) bool {
	if out.ID != m.DeploymentID.ValueString() || out.State == "" || out.Rollout.State == "" {
		return false
	}
	m.ID, m.State, m.RolloutState = types.StringValue(out.ID), types.StringValue(out.State), types.StringValue(out.Rollout.State)
	return true
}
func (r *deploymentReconciliationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m deploymentReconciliationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out deploymentReconciliationResponse
	params := client.Params{"deployment": m.DeploymentID.ValueString()}
	if _, err := r.c.Do(ctx, client.OpReconcileDeployment, params, map[string]any{}, &out); err != nil {
		fail(&resp.Diagnostics, "Reconciling the deployment failed", err)
		return
	}
	if !m.set(out) {
		resp.Diagnostics.AddError("Invalid reconciliation response", "The API did not return the requested deployment and rollout state.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *deploymentReconciliationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m deploymentReconciliationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// getDeployment answers a Deployment, which has no rollout: the rollout state stays the one the reconciliation
	// answered (this resource records that one-shot request; it never changes afterwards).
	var out struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	err := r.c.Get(ctx, client.OpGetDeployment, client.Params{"deployment": m.DeploymentID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the reconciled deployment failed", err)
		return
	}
	if out.ID != m.DeploymentID.ValueString() || out.State == "" {
		resp.Diagnostics.AddError("Invalid deployment response", "The API returned a different deployment or no state.")
		return
	}
	m.ID, m.State = types.StringValue(out.ID), types.StringValue(out.State)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (*deploymentReconciliationResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Deployment reconciliation is immutable", "Use a separate resource instance for a different deployment.")
}
func (*deploymentReconciliationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}
func (*deploymentReconciliationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := strings.TrimSpace(req.ID)
	if !deploymentRe.MatchString(id) {
		resp.Diagnostics.AddError("Invalid deployment ID", "Use dep_ followed by 20 lowercase hexadecimal characters.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("deployment_id"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
