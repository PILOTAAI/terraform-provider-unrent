package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_compliance_code_gate, an environment's code-scanning policy (the code deploy
// gate, docs/code-scanning.md): per category off, report or block, and Opengrep in the build. Overriding a held deploy
// stays an approver's passkey in the console; accepting a finding is the console's triage. Free on every plan. Fields
// left out keep the environment's value. Destroying it puts the default policy back.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type complianceCodeGateResource struct{ base }

func newComplianceCodeGateResource() resource.Resource { return &complianceCodeGateResource{} }

type complianceCodeGateModel struct {
	ID                    types.String `tfsdk:"id"`
	Environment           types.String `tfsdk:"environment"`
	SecretScanning        types.String `tfsdk:"secret_scanning"`
	DependencyScanning    types.String `tfsdk:"dependency_scanning"`
	DependencyMinSeverity types.String `tfsdk:"dependency_min_severity"`
	StaticAnalysis        types.String `tfsdk:"static_analysis"`
	Opengrep              types.Bool   `tfsdk:"opengrep"`
}

// complianceCodeGateAPI is the ComplianceCodeGate component.
type complianceCodeGateAPI struct {
	Gate complianceCodeGateBody `json:"gate"`
}

// complianceCodeGateBody is the component itself (api_contract_test.go checks its fields).
type complianceCodeGateBody struct {
	Env                   string `json:"env"`
	SecretScanning        string `json:"secret_scanning"`
	DependencyScanning    string `json:"dependency_scanning"`
	DependencyMinSeverity string `json:"dependency_min_severity"`
	StaticAnalysis        string `json:"static_analysis"`
	Opengrep              bool   `json:"opengrep"`
	Source                string `json:"source"`
}

func (r *complianceCodeGateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compliance_code_gate"
}

func (r *complianceCodeGateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	mode := func(what string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, Validators: []validator.String{stringvalidator.OneOf("off", "report", "block")},
			MarkdownDescription: what + ": `off`, `report` (scan and record) or `block` (a build with an open finding of this category does not deploy). Left out: the environment's value."}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An environment's code-scanning policy, the code deploy gate (one per environment): per category off, report or block, and whether builds run Opengrep with Unrent's rules. Overriding a held deploy stays an approver's passkey in the console, and accepting a finding is the console's triage. " +
			"Fields left out keep the environment's value. Destroying it puts the default back: off, or for production-tier environments once compliance scope is set, secrets block and the rest report. Needs an admin of the environment's project and the `manage` scope (never a CI token); free on every plan.",
		Attributes: map[string]schema.Attribute{
			"id":                  schema.StringAttribute{Computed: true, PlanModifiers: keep},
			"environment":         schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()}},
			"secret_scanning":     mode("Secrets in the code"),
			"dependency_scanning": mode("Vulnerable dependencies"),
			"dependency_min_severity": schema.StringAttribute{Optional: true, Computed: true, PlanModifiers: keep, Validators: []validator.String{stringvalidator.OneOf("critical", "high", "medium", "low")},
				MarkdownDescription: "Dependency findings at or above this severity block (with `dependency_scanning = \"block\"`): `critical`, `high`, `medium` or `low`."},
			"static_analysis": mode("Static analysis (SARIF uploads, GitHub code scanning, Opengrep)"),
			"opengrep":        schema.BoolAttribute{Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}, MarkdownDescription: "Run Opengrep with Unrent's rules in the build (needs the agent's Opengrep image)."},
		},
	}
}

func (r *complianceCodeGateResource) params(env string) client.Params {
	return client.Params{"env": env}
}

func (r *complianceCodeGateResource) set(m *complianceCodeGateModel, a *complianceCodeGateAPI) {
	g := a.Gate
	m.ID = types.StringValue(g.Env)
	m.Environment = types.StringValue(g.Env)
	m.SecretScanning = types.StringValue(g.SecretScanning)
	m.DependencyScanning = types.StringValue(g.DependencyScanning)
	m.DependencyMinSeverity = types.StringValue(g.DependencyMinSeverity)
	m.StaticAnalysis = types.StringValue(g.StaticAnalysis)
	m.Opengrep = types.BoolValue(g.Opengrep)
}

// apply sends the fields the configuration sets (the others keep the environment's value).
func (r *complianceCodeGateResource) apply(ctx context.Context, m *complianceCodeGateModel) error {
	b := map[string]any{}
	for k, v := range map[string]types.String{"secret_scanning": m.SecretScanning, "dependency_scanning": m.DependencyScanning, "dependency_min_severity": m.DependencyMinSeverity, "static_analysis": m.StaticAnalysis} {
		if !v.IsNull() && !v.IsUnknown() {
			b[k] = v.ValueString()
		}
	}
	if !m.Opengrep.IsNull() && !m.Opengrep.IsUnknown() {
		b["opengrep"] = m.Opengrep.ValueBool()
	}
	var out complianceCodeGateAPI
	if _, err := r.c.Do(ctx, client.OpSetComplianceCodeGate, r.params(m.Environment.ValueString()), b, &out); err != nil {
		return err
	}
	r.set(m, &out)
	return nil
}

func (r *complianceCodeGateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m complianceCodeGateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the code gate failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceCodeGateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m complianceCodeGateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the code gate failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceCodeGateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m complianceCodeGateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env := m.Environment.ValueString()
	if env == "" {
		env = m.ID.ValueString() // after an import
	}
	var out complianceCodeGateAPI
	err := r.c.Get(ctx, client.OpGetComplianceCodeGate, r.params(env), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the code gate failed", err)
		return
	}
	r.set(&m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete puts the environment's default policy back.
func (r *complianceCodeGateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m complianceCodeGateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.c.Do(ctx, client.OpResetComplianceCodeGate, r.params(m.Environment.ValueString()), nil, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Putting the code gate's default back failed", err)
	}
}

func (r *complianceCodeGateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<environment>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
}
