package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_compliance_control, one control's declarative settings (one per control of
// the catalogue): its owner, whether it is out of scope (with the reason) and its thresholds. Its tests, evidence and
// tasks stay the console's. The add-on's (the API answers 402 without it). Destroying it puts the defaults back: no
// owner, in scope, every threshold at its default.

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type complianceControlResource struct{ base }

func newComplianceControlResource() resource.Resource { return &complianceControlResource{} }

type complianceControlModel struct {
	ID              types.String `tfsdk:"id"`
	Control         types.String `tfsdk:"control"`
	Owner           types.String `tfsdk:"owner"`
	Excluded        types.Bool   `tfsdk:"excluded"`
	ExclusionReason types.String `tfsdk:"exclusion_reason"`
	Thresholds      types.Map    `tfsdk:"thresholds"`
	Title           types.String `tfsdk:"title"`
}

// complianceControlAPI is the ComplianceControl component.
type complianceControlAPI struct {
	Control complianceControlBody `json:"control"`
}

// complianceControlBody is the component itself (api_contract_test.go checks its fields).
type complianceControlBody struct {
	ID              string  `json:"id"`
	Title           string  `json:"title"`
	Owner           *string `json:"owner"`
	Excluded        bool    `json:"excluded"`
	ExclusionReason *string `json:"exclusion_reason"`
	Thresholds      map[string]struct {
		Value   int64 `json:"value"`
		Default int64 `json:"default"`
	} `json:"thresholds"`
}

func (r *complianceControlResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compliance_control"
}

func (r *complianceControlResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One compliance control's settings (one per control of the catalogue): its owner, whether it is out of scope (with the reason) and its thresholds. Its tests, evidence and tasks stay in the console. " +
			"Needs an org admin, the `manage` scope (never a CI token) and the compliance add-on. Every change is audited; a new owner is evidence (GOV-03). Destroying it puts the defaults back: no owner, in scope, every threshold at its default.",
		Attributes: map[string]schema.Attribute{
			"id":       schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"control":  schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Z]{2,4}-[0-9]{2}$`), "a control id such as CHG-04")}, MarkdownDescription: "The control, e.g. `CHG-04`."},
			"owner":    schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^usr_[0-9a-z]{16,32}$`), "a member's user id (usr_…)")}, MarkdownDescription: "The member who owns it (a user id); unset: no owner."},
			"excluded": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Out of scope (needs `exclusion_reason`). Default false."},
			"exclusion_reason": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.LengthBetween(10, 300), stringvalidator.RegexMatches(regexpMust(`^[^\x00-\x1f\x7f]*$`), "no control characters")},
				MarkdownDescription: "Why it is out of scope, 10–300 characters (with `excluded = true`)."},
			"thresholds": schema.MapAttribute{Optional: true, ElementType: types.Int64Type, Validators: []validator.Map{mapvalidator.SizeAtLeast(1)}, MarkdownDescription: "Threshold name → value within its bounds (the API refuses a name the control does not have, or a value out of bounds). Thresholds left out keep their default."},
			"title":      schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

func (r *complianceControlResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m complianceControlModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Excluded.IsUnknown() || m.ExclusionReason.IsUnknown() {
		return
	}
	excluded := m.Excluded.ValueBool()
	if excluded && m.ExclusionReason.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("exclusion_reason"), "Why is it out of scope?", "excluded = true needs exclusion_reason (10–300 characters).")
	}
	if !excluded && !m.ExclusionReason.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("exclusion_reason"), "Not excluded", "exclusion_reason is only for excluded = true.")
	}
}

func (r *complianceControlResource) params(id string) client.Params {
	return client.Params{"compliancecontrol": id}
}

// set writes the API's view into m. Thresholds: the ones the configuration names (prior), and any that differ from
// their default (a change in the console shows as drift).
func (r *complianceControlResource) set(ctx context.Context, m *complianceControlModel, a *complianceControlAPI, prior map[string]int64) {
	c := a.Control
	m.ID = types.StringValue(c.ID)
	m.Control = types.StringValue(c.ID)
	m.Title = types.StringValue(c.Title)
	m.Owner = nullStr(c.Owner)
	m.Excluded = types.BoolValue(c.Excluded)
	m.ExclusionReason = nullStr(c.ExclusionReason)
	th := map[string]int64{}
	for k, t := range c.Thresholds {
		if _, named := prior[k]; named || t.Value != t.Default {
			th[k] = t.Value
		}
	}
	if len(th) == 0 {
		m.Thresholds = types.MapNull(types.Int64Type)
		return
	}
	m.Thresholds, _ = types.MapValueFrom(ctx, types.Int64Type, th)
}

func (r *complianceControlResource) named(ctx context.Context, v types.Map) map[string]int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	out := map[string]int64{}
	_ = v.ElementsAs(ctx, &out, false)
	return out
}

// apply makes the control match m: owner, exclusion, and every threshold the control has (named ones set, the others
// back to their default).
func (r *complianceControlResource) apply(ctx context.Context, m *complianceControlModel) error {
	id := m.Control.ValueString()
	var cur complianceControlAPI
	if err := r.c.Get(ctx, client.OpGetComplianceControl, r.params(id), nil, &cur); err != nil {
		return err
	}
	want := r.named(ctx, m.Thresholds)
	th := map[string]any{}
	keys := make([]string, 0, len(cur.Control.Thresholds))
	for k := range cur.Control.Thresholds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		th[k] = nil
	}
	for k, v := range want {
		th[k] = v // a name the control does not have: the API says so
	}
	b := map[string]any{"owner": nil, "excluded": m.Excluded.ValueBool(), "thresholds": th}
	if !m.Owner.IsNull() {
		b["owner"] = m.Owner.ValueString()
	}
	if m.Excluded.ValueBool() {
		b["reason"] = m.ExclusionReason.ValueString()
	}
	var out complianceControlAPI
	if _, err := r.c.Do(ctx, client.OpSetComplianceControl, r.params(id), b, &out); err != nil {
		return err
	}
	r.set(ctx, m, &out, want)
	return nil
}

func (r *complianceControlResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m complianceControlModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the compliance control failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceControlResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m complianceControlModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the compliance control failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceControlResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m complianceControlModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.Control.ValueString()
	if id == "" {
		id = m.ID.ValueString() // after an import
	}
	var out complianceControlAPI
	err := r.c.Get(ctx, client.OpGetComplianceControl, r.params(id), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the compliance control failed", err)
		return
	}
	r.set(ctx, &m, &out, r.named(ctx, m.Thresholds))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete puts the defaults back: no owner, in scope, every threshold at its default.
func (r *complianceControlResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m complianceControlModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.Owner, m.Excluded, m.ExclusionReason, m.Thresholds = types.StringNull(), types.BoolValue(false), types.StringNull(), types.MapNull(types.Int64Type)
	if err := r.apply(ctx, &m); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Putting the compliance control's defaults back failed", err)
	}
}

func (r *complianceControlResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<control>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("control"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
}
