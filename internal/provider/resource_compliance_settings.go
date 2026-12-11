package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_compliance_settings, the compliance program (one per organisation): the
// frameworks in scope. Creating it starts the program when it is not started yet (docs/compliance.md §7.1: from then on
// failing controls open tasks, phase by phase); a started one only gets its frameworks. The program cannot be stopped,
// so destroying the resource only forgets it (with a warning); the frameworks stay as they are. Evidence, audits,
// access reviews and exports stay in the console (§2).

import (
	"context"
	"errors"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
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

// src/compliance/catalogue.ts FRAMEWORK_IDS (the API's enum; TestComplianceFrameworksMatchTheAPI keeps them equal).
var complianceFrameworkIDs = []string{"tsc-2017", "iso27001-2022", "pci-dss-4.0.1", "nist-csf-2.0", "nist-800-53r5", "ssdf-1.1"}

type complianceSettingsResource struct{ base }

func newComplianceSettingsResource() resource.Resource { return &complianceSettingsResource{} }

type complianceSettingsModel struct {
	ID         types.String `tfsdk:"id"`
	Frameworks types.Set    `tfsdk:"frameworks"`
	StartedAt  types.Int64  `tfsdk:"started_at"`
	StartedBy  types.String `tfsdk:"started_by"`
}

// complianceSettingsAPI is the ComplianceSettings component.
type complianceSettingsAPI struct {
	Settings complianceSettingsBody `json:"settings"`
}

// complianceSettingsBody is the component itself (api_contract_test.go checks its fields).
type complianceSettingsBody struct {
	Started    bool     `json:"started"`
	StartedAt  *int64   `json:"started_at"`
	StartedBy  *string  `json:"started_by"`
	Frameworks []string `json:"frameworks"`
}

func (r *complianceSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compliance_settings"
}

func (r *complianceSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The compliance program (one per organisation): the frameworks in scope. Creating it starts the program when it is not started yet; from then on failing controls open tasks and `control_failing` alerts, phase by phase (foundations at once, policies and records after 14 days, exercises after 45). " +
			"The program cannot be stopped: destroying this resource only removes it from the state, and the frameworks stay. Evidence, audits, access reviews and exports stay in the console. Needs an org admin and the `manage` scope (never a CI token); free on every plan.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"frameworks": schema.SetAttribute{
				Required: true, ElementType: types.StringType,
				MarkdownDescription: "The frameworks in scope (at least one): `tsc-2017` (SOC 2), `iso27001-2022`, `pci-dss-4.0.1`, `nist-csf-2.0`, `nist-800-53r5`, `ssdf-1.1`.",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(stringvalidator.OneOf(complianceFrameworkIDs...))},
			},
			"started_at": schema.Int64Attribute{Computed: true, MarkdownDescription: "When the program started (ms since the epoch).", PlanModifiers: []planmodifier.Int64{complianceKeepInt64{}}},
			"started_by": schema.StringAttribute{Computed: true, MarkdownDescription: "Who started it.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

// complianceKeepInt64 keeps a computed integer known across updates (UseStateForUnknown for Int64).
type complianceKeepInt64 struct{}

func (complianceKeepInt64) Description(context.Context) string { return "keeps the value in the state" }
func (complianceKeepInt64) MarkdownDescription(context.Context) string {
	return "keeps the value in the state"
}
func (complianceKeepInt64) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	if !req.StateValue.IsNull() && resp.PlanValue.IsUnknown() {
		resp.PlanValue = req.StateValue
	}
}

func (r *complianceSettingsResource) set(ctx context.Context, m *complianceSettingsModel, a *complianceSettingsAPI) {
	m.ID = types.StringValue(r.c.Org + "/compliance-settings")
	fws := append([]string(nil), a.Settings.Frameworks...)
	sort.Strings(fws)
	m.Frameworks, _ = types.SetValueFrom(ctx, types.StringType, fws)
	if a.Settings.StartedAt != nil {
		m.StartedAt = types.Int64Value(*a.Settings.StartedAt)
	} else {
		m.StartedAt = types.Int64Null()
	}
	m.StartedBy = nullStr(a.Settings.StartedBy)
}

func (r *complianceSettingsResource) frameworks(ctx context.Context, m *complianceSettingsModel) ([]string, error) {
	var fws []string
	if d := m.Frameworks.ElementsAs(ctx, &fws, false); d.HasError() {
		return nil, errorf("frameworks: %v", d)
	}
	sort.Strings(fws)
	return fws, nil
}

// apply starts the program when it is not started, else sets its frameworks.
func (r *complianceSettingsResource) apply(ctx context.Context, m *complianceSettingsModel) error {
	fws, err := r.frameworks(ctx, m)
	if err != nil {
		return err
	}
	var cur complianceSettingsAPI
	if err := r.c.Get(ctx, client.OpGetComplianceSettings, nil, nil, &cur); err != nil {
		return err
	}
	var out complianceSettingsAPI
	op := client.OpSetComplianceSettings
	if !cur.Settings.Started {
		op = client.OpStartComplianceProgram
	}
	_, err = r.c.Do(ctx, op, nil, map[string]any{"frameworks": fws}, &out)
	var ae *client.Error
	if op == client.OpStartComplianceProgram && errors.As(err, &ae) && ae.Status == 409 {
		// Started meanwhile (in the console): set the frameworks instead.
		_, err = r.c.Do(ctx, client.OpSetComplianceSettings, nil, map[string]any{"frameworks": fws}, &out)
	}
	if err != nil {
		return err
	}
	r.set(ctx, m, &out)
	return nil
}

func (r *complianceSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m complianceSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Starting the compliance program failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m complianceSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the compliance frameworks failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m complianceSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out complianceSettingsAPI
	if err := r.c.Get(ctx, client.OpGetComplianceSettings, nil, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading the compliance program failed", err)
		return
	}
	if !out.Settings.Started {
		resp.State.RemoveResource(ctx) // not started (an import before the start): nothing to manage yet
		return
	}
	r.set(ctx, &m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete forgets the program: it cannot be stopped.
func (r *complianceSettingsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The compliance program keeps running",
		"A started compliance program cannot be stopped: unrent_compliance_settings is removed from the state only, and the frameworks in scope stay as they are. Change them in the console or with a new unrent_compliance_settings.")
}

func (r *complianceSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
