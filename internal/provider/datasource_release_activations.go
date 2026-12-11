package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type releaseActivationsDataSource struct{ dsBase }

func newReleaseActivationsDataSource() datasource.DataSource { return &releaseActivationsDataSource{} }

type releaseActivationsModel struct {
	DeploymentID    types.String `tfsdk:"deployment_id"`
	ActivationsJSON types.String `tfsdk:"activations_json"`
	IntentJSON      types.String `tfsdk:"intent_json"`
	DecisionsJSON   types.String `tfsdk:"decisions_json"`
	PolicyJSON      types.String `tfsdk:"policy_json"`
	SuitesJSON      types.String `tfsdk:"suites_json"`
}

func (d *releaseActivationsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_release_activations"
}

func (d *releaseActivationsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Agent-signed activation receipts available for a deployment. Requires read access to the deployment's environment.",
		Attributes: map[string]schema.Attribute{
			"deployment_id":    schema.StringAttribute{Required: true, MarkdownDescription: "The deployment ID.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^dep_[0-9a-f]{20}$`), "a deployment ID")}},
			"activations_json": schema.StringAttribute{Computed: true, MarkdownDescription: "A JSON array of available receipts and their signer information. An empty array provides no evidence of activation."},
			"intent_json":      schema.StringAttribute{Computed: true, MarkdownDescription: "The immutable release intent captured before activation, or null for deployments created before intent capture was available."},
			"decisions_json":   schema.StringAttribute{Computed: true, MarkdownDescription: "Latest immutable allow or hold decision bundles per placement, including policy and signed observations for independent verification."},
			"policy_json":      schema.StringAttribute{Computed: true, MarkdownDescription: "The integrity-checked current policy for the frozen scope, including its current revision and whether it supersedes the intent revision; null for deployments without release policy."},
			"suites_json":      schema.StringAttribute{Computed: true, MarkdownDescription: "Passkey-approved customer HTTP regression suite registrations scoped to the deployment's exact resource incarnation."},
		},
	}
}

func (d *releaseActivationsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model releaseActivationsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Activations []json.RawMessage `json:"release_activations"`
		Intent      json.RawMessage   `json:"release_intent"`
		Decisions   []json.RawMessage `json:"release_decisions"`
		Policy      json.RawMessage   `json:"release_policy_current"`
		Suites      []json.RawMessage `json:"release_regression_suites"`
	}
	if err := d.c.Get(ctx, client.OpGetDeployment, client.Params{"deployment": model.DeploymentID.ValueString()}, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading release activation receipts failed", err)
		return
	}
	if out.Activations == nil {
		out.Activations = []json.RawMessage{}
	}
	data, err := json.Marshal(out.Activations)
	if err != nil {
		fail(&resp.Diagnostics, "Encoding release activation receipts failed", err)
		return
	}
	model.ActivationsJSON = types.StringValue(string(data))
	if out.Suites == nil {
		out.Suites = []json.RawMessage{}
	}
	suiteData, err := json.Marshal(out.Suites)
	if err != nil {
		fail(&resp.Diagnostics, "Encoding registered release suites failed", err)
		return
	}
	model.SuitesJSON = types.StringValue(string(suiteData))
	if out.Decisions == nil {
		out.Decisions = []json.RawMessage{}
	}
	decisionData, err := json.Marshal(out.Decisions)
	if err != nil {
		fail(&resp.Diagnostics, "Encoding release verification decisions failed", err)
		return
	}
	model.DecisionsJSON = types.StringValue(string(decisionData))
	if len(out.Policy) == 0 || string(out.Policy) == "null" {
		model.PolicyJSON = types.StringNull()
	} else {
		model.PolicyJSON = types.StringValue(string(out.Policy))
	}
	if len(out.Intent) == 0 || string(out.Intent) == "null" {
		model.IntentJSON = types.StringNull()
	} else {
		model.IntentJSON = types.StringValue(string(out.Intent))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
