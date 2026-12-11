package provider

// Evaluates the signed observations for one frozen deployment intent. The evaluation is idempotent; an allow may
// resume a previously requested activation, which remains subject to the deployment's normal agent gates/approval.

import (
	"context"
	"encoding/json"
	"fmt"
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

type releaseDecisionEvaluationResource struct{ base }
type releaseDecisionEvaluationModel struct {
	ID            types.String `tfsdk:"id"`
	Environment   types.String `tfsdk:"environment"`
	DeploymentID  types.String `tfsdk:"deployment_id"`
	Intent        types.String `tfsdk:"intent"`
	DecisionsJSON types.String `tfsdk:"decisions_json"`
}
type releaseDecisionEvaluationResponse struct {
	Deployment string            `json:"deployment"`
	Intent     string            `json:"intent"`
	Decisions  []json.RawMessage `json:"decisions"`
}
type deploymentDecisionsResponse struct {
	ID            string `json:"id"`
	Env           string `json:"env"`
	ReleaseIntent struct {
		Digest string `json:"digest"`
	} `json:"release_intent"`
	Decisions []json.RawMessage `json:"release_decisions"`
}

var releaseIntentDigestRe = regexpMust(`^sha256:[a-f0-9]{64}$`)

func newReleaseDecisionEvaluationResource() resource.Resource {
	return &releaseDecisionEvaluationResource{}
}
func (r *releaseDecisionEvaluationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_release_decision_evaluation"
}
func (r *releaseDecisionEvaluationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Evaluate the signed observations already submitted for an exact frozen release intent. The API verifies their issuer, scope, policy revision, freshness and sequence. An allow may resume a previously requested activation, still subject to its normal approval and agent gates. Needs the `deploy` scope. Destroy only forgets the evaluation.", Attributes: map[string]schema.Attribute{
		"id":             schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"environment":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"deployment_id":  schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(deploymentRe, "a deployment id (dep_…)")}},
		"intent":         schema.StringAttribute{Computed: true, MarkdownDescription: "Digest of the deployment's immutable release intent."},
		"decisions_json": schema.StringAttribute{Computed: true, MarkdownDescription: "JSON array of immutable per-placement decisions."},
	}}
}
func (m *releaseDecisionEvaluationModel) set(out releaseDecisionEvaluationResponse) error {
	if out.Deployment != m.DeploymentID.ValueString() || !releaseIntentDigestRe.MatchString(out.Intent) || len(out.Decisions) > 10 {
		return fmt.Errorf("the API returned an invalid release decision evaluation")
	}
	if out.Decisions == nil {
		out.Decisions = []json.RawMessage{}
	}
	b, err := json.Marshal(out.Decisions)
	if err != nil {
		return err
	}
	m.ID, m.Intent, m.DecisionsJSON = types.StringValue(out.Deployment), types.StringValue(out.Intent), types.StringValue(string(b))
	return nil
}
func (r *releaseDecisionEvaluationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m releaseDecisionEvaluationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out releaseDecisionEvaluationResponse
	params := client.Params{"env": m.Environment.ValueString(), "deployment": m.DeploymentID.ValueString()}
	if _, err := r.c.Do(ctx, client.OpEvaluateReleaseDecision, params, map[string]any{}, &out); err != nil {
		fail(&resp.Diagnostics, "Evaluating the release decision failed", err)
		return
	}
	if err := m.set(out); err != nil {
		fail(&resp.Diagnostics, "Invalid release decision response", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *releaseDecisionEvaluationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m releaseDecisionEvaluationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out deploymentDecisionsResponse
	if err := r.c.Get(ctx, client.OpGetDeployment, client.Params{"deployment": m.DeploymentID.ValueString()}, nil, &out); client.IsNotFound(err) {
		// The deployment is gone: this one-shot evaluation has nothing left to describe.
		resp.Diagnostics.AddWarning("Deployment no longer exists", "Unrent has no deployment "+m.DeploymentID.ValueString()+"; the release decision evaluation was removed from state.")
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		fail(&resp.Diagnostics, "Reading release decisions failed", err)
		return
	}
	if out.ID != m.DeploymentID.ValueString() || out.Env != m.Environment.ValueString() {
		resp.Diagnostics.AddError("Invalid deployment response", "The API returned a different deployment or environment.")
		return
	}
	evaluated := releaseDecisionEvaluationResponse{Deployment: out.ID, Intent: out.ReleaseIntent.Digest, Decisions: out.Decisions}
	if err := m.set(evaluated); err != nil {
		fail(&resp.Diagnostics, "Invalid release decision response", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (*releaseDecisionEvaluationResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Release decision evaluations are immutable", "Use a new resource instance for another deployment.")
}
func (*releaseDecisionEvaluationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}
func (*releaseDecisionEvaluationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	env, deployment, ok := strings.Cut(req.ID, "/")
	if !ok || !envRe.MatchString(env) || !deploymentRe.MatchString(deployment) {
		resp.Diagnostics.AddError("Invalid release decision import ID", "Use <environment>/<deployment_id>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), env)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("deployment_id"), deployment)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), deployment)...)
}
