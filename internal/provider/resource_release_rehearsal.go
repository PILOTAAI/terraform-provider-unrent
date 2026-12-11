package provider

// A managed rehearsal is tied to an immutable deployment intent. Destroy only forgets this Terraform record.

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type releaseRehearsalResource struct{ base }
type releaseRehearsalModel struct {
	ID           types.String `tfsdk:"id"`
	Environment  types.String `tfsdk:"environment"`
	DeploymentID types.String `tfsdk:"deployment_id"`
	Platform     types.String `tfsdk:"platform"`
	TargetAgent  types.String `tfsdk:"target_agent"`
	RequestID    types.String `tfsdk:"request_id"`
	JobID        types.String `tfsdk:"job_id"`
	State        types.String `tfsdk:"state"`
	Eligible     types.Bool   `tfsdk:"eligible"`
	Outcome      types.String `tfsdk:"outcome"`
}
type releaseRehearsalAck struct {
	Rehearsal  string `json:"rehearsal"`
	Deployment string `json:"deployment"`
	JobID      string `json:"job_id"`
	State      string `json:"state"`
}
type releaseRehearsalView struct {
	Rehearsal struct {
		ID         string  `json:"id"`
		Deployment string  `json:"deployment"`
		JobID      *string `json:"job_id"`
		State      string  `json:"state"`
		Eligible   bool    `json:"eligible"`
		Outcome    *string `json:"outcome"`
	} `json:"rehearsal"`
}

var releaseRehearsalAgentRe = regexpMust(`^agt_[0-9a-z]{16,32}$`)
var releaseRehearsalIDRe = regexpMust(`^rhr_[0-9a-f]{20}$`)

func newReleaseRehearsalResource() resource.Resource { return &releaseRehearsalResource{} }
func (r *releaseRehearsalResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_release_rehearsal"
}
func (r *releaseRehearsalResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Request an intent-bound managed rehearsal on a trusted isolated nonproduction agent. Unrent fixes the image, digest, health check and resource limits from the frozen release intent; Terraform cannot supply commands, environment, mounts or network overrides. Destroy forgets this record and does not delete immutable evidence. Needs the `deploy` scope and may wait for passkey approval.", Attributes: map[string]schema.Attribute{
		"id":            schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"environment":   schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"deployment_id": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(deploymentRe, "a deployment id (dep_…)")}},
		"platform":      schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("linux/amd64", "linux/arm64")}},
		"target_agent":  schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(releaseRehearsalAgentRe, "a server id (agt_…)")}},
		"request_id":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9_-]{12,80}$`), "a 12–80 character idempotency key")}},
		"job_id":        schema.StringAttribute{Computed: true}, "state": schema.StringAttribute{Computed: true},
		"eligible": schema.BoolAttribute{Computed: true}, "outcome": schema.StringAttribute{Computed: true},
	}}
}
func (r *releaseRehearsalResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m releaseRehearsalModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	params := client.Params{"env": m.Environment.ValueString(), "deployment": m.DeploymentID.ValueString()}
	body := map[string]any{"platform": m.Platform.ValueString(), "target_agent": m.TargetAgent.ValueString(), "request_id": m.RequestID.ValueString()}
	var ack releaseRehearsalAck
	if _, err := r.c.Do(ctx, client.OpStartReleaseRehearsal, params, body, &ack); err != nil {
		fail(&resp.Diagnostics, "Starting the release rehearsal failed", err)
		return
	}
	if !releaseRehearsalIDRe.MatchString(ack.Rehearsal) || ack.Deployment != m.DeploymentID.ValueString() || ack.JobID == "" || ack.State == "" {
		resp.Diagnostics.AddError("Invalid release rehearsal response", "The API returned an incomplete or mismatched rehearsal acknowledgement.")
		return
	}
	m.ID, m.JobID, m.State = types.StringValue(ack.Rehearsal), types.StringValue(ack.JobID), types.StringValue(ack.State)
	// Terraform/OpenTofu requires every computed value to be concrete after Create.
	// The acknowledgement does not yet contain an eligibility result, so represent
	// that explicitly as false/null until Read refreshes the authoritative rehearsal.
	m.Eligible, m.Outcome = types.BoolValue(false), types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *releaseRehearsalResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m releaseRehearsalModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !releaseRehearsalIDRe.MatchString(m.ID.ValueString()) {
		resp.Diagnostics.AddError("Invalid release rehearsal state", "The stored rehearsal id is malformed.")
		return
	}
	var view releaseRehearsalView
	err := r.c.Get(ctx, client.OpGetReleaseRehearsal, client.Params{"env": m.Environment.ValueString(), "deployment": m.DeploymentID.ValueString(), "rehearsal": m.ID.ValueString()}, nil, &view)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the release rehearsal failed", err)
		return
	}
	if view.Rehearsal.ID != m.ID.ValueString() || view.Rehearsal.Deployment != m.DeploymentID.ValueString() {
		resp.Diagnostics.AddError("Invalid release rehearsal response", fmt.Sprintf("The API returned rehearsal %q for deployment %q.", view.Rehearsal.ID, view.Rehearsal.Deployment))
		return
	}
	m.State, m.Eligible = types.StringValue(view.Rehearsal.State), types.BoolValue(view.Rehearsal.Eligible)
	if view.Rehearsal.JobID != nil {
		m.JobID = types.StringValue(*view.Rehearsal.JobID)
	}
	if view.Rehearsal.Outcome != nil {
		m.Outcome = types.StringValue(*view.Rehearsal.Outcome)
	} else {
		m.Outcome = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *releaseRehearsalResource) Update(ctx context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Invalid release rehearsal update", "All rehearsal request fields require replacement; create a new request id to run another rehearsal.")
}
func (r *releaseRehearsalResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}
