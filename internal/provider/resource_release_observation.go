package provider

// A customer-signed, immutable release observation submitted for one frozen deployment intent.
// Destroy forgets the local declaration; Unrent evidence is append-only and is never retracted.

import (
	"context"
	"encoding/json"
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

type releaseObservationResource struct{ base }
type releaseObservationModel struct {
	ID              types.String `tfsdk:"id"`
	Environment     types.String `tfsdk:"environment"`
	DeploymentID    types.String `tfsdk:"deployment_id"`
	ObservationJSON types.String `tfsdk:"observation_json"`
	Digest          types.String `tfsdk:"digest"`
}
type releaseObservationAck struct {
	Digest string `json:"digest"`
	Stored bool   `json:"stored"`
}
type releaseObservationDeployment struct {
	ID            string `json:"id"`
	Env           string `json:"env"`
	ReleaseIntent struct {
		Digest string `json:"digest"`
	} `json:"release_intent"`
}

var releaseObservationDigestRe = regexpMust(`^sha256:[a-f0-9]{64}$`)

func newReleaseObservationResource() resource.Resource { return &releaseObservationResource{} }
func (r *releaseObservationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_release_observation"
}
func (r *releaseObservationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{MarkdownDescription: "Submit a customer-signed observation for a frozen release intent. The API verifies the signature, trusted issuer, deployment scope, policy revision, freshness, sequence and coverage. Evidence is append-only: destroy only forgets this Terraform declaration. Needs the `deploy` scope. The signed payload is stored in Terraform state and is marked sensitive.", Attributes: map[string]schema.Attribute{
		"id":               schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"environment":      schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"deployment_id":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(deploymentRe, "a deployment id (dep_…)")}},
		"observation_json": schema.StringAttribute{Required: true, Sensitive: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.LengthBetween(2, 131072)}},
		"digest":           schema.StringAttribute{Computed: true, MarkdownDescription: "Content digest assigned by Unrent to the verified immutable observation."},
	}}
}
func (m *releaseObservationModel) observation() (json.RawMessage, string, error) {
	raw := []byte(m.ObservationJSON.ValueString())
	if !json.Valid(raw) {
		return nil, "", fmt.Errorf("observation_json must be valid JSON")
	}
	var fields struct {
		Type   string `json:"type"`
		Intent string `json:"intent"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil || fields.Type != "unrent.release-observation/v1" || !releaseObservationDigestRe.MatchString(fields.Intent) {
		return nil, "", fmt.Errorf("observation_json must contain a version 1 release observation with a sha256 intent")
	}
	return json.RawMessage(raw), fields.Intent, nil
}
func (m *releaseObservationModel) set(ack releaseObservationAck) error {
	if !releaseObservationDigestRe.MatchString(ack.Digest) {
		return fmt.Errorf("the API returned an invalid release observation digest")
	}
	m.Digest, m.ID = types.StringValue(ack.Digest), types.StringValue(ack.Digest)
	return nil
}
func (r *releaseObservationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m releaseObservationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	observation, _, err := m.observation()
	if err != nil {
		resp.Diagnostics.AddError("Invalid release observation", err.Error())
		return
	}
	var ack releaseObservationAck
	params := client.Params{"env": m.Environment.ValueString(), "deployment": m.DeploymentID.ValueString()}
	if _, err := r.c.Do(ctx, client.OpSubmitReleaseObservation, params, map[string]any{"observation": observation}, &ack); err != nil {
		fail(&resp.Diagnostics, "Submitting the release observation failed", err)
		return
	}
	if err := m.set(ack); err != nil {
		fail(&resp.Diagnostics, "Invalid release observation response", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (r *releaseObservationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m releaseObservationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, intent, err := m.observation()
	if err != nil {
		fail(&resp.Diagnostics, "Invalid stored release observation", err)
		return
	}
	var deployment releaseObservationDeployment
	err = r.c.Get(ctx, client.OpGetDeployment, client.Params{"deployment": m.DeploymentID.ValueString()}, nil, &deployment)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the release observation deployment failed", err)
		return
	}
	if deployment.ID != m.DeploymentID.ValueString() || deployment.Env != m.Environment.ValueString() || deployment.ReleaseIntent.Digest != intent {
		resp.Diagnostics.AddError("Invalid release observation deployment", "The API returned a different deployment, environment or frozen intent.")
		return
	}
	if !releaseObservationDigestRe.MatchString(m.Digest.ValueString()) || m.ID.ValueString() != m.Digest.ValueString() {
		resp.Diagnostics.AddError("Invalid release observation state", "The stored observation digest is missing or inconsistent.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
func (*releaseObservationResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Release observations are immutable", "Changing an observation requires a new signed sequence and resource instance.")
}
func (*releaseObservationResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}
