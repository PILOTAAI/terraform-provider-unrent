package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_compliance_residency, the organisation's data residency policy (one per
// organisation, docs/compliance-gdpr.md §4): the zones personal data may be stored and processed in, and exact hosts
// allowed in a zone they cannot be proven to be in. Setting it is a policy job on every server (policy.residency.set),
// held for approver passkeys: the provider prints the approval page, waits, then follows each job until the server
// applied it (or refused a policy its own destinations would break). Free on every plan. Destroying it removes the
// policy, which is the same approved policy job.

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// src/compliance/gdpr/residency.ts ZONES (the API's enum; TestComplianceZonesMatchTheAPI keeps them equal).
var complianceResidencyZones = []string{"eu", "uk", "ch", "us", "ca", "mx", "br", "jp", "kr", "au", "nz", "sg", "in", "id", "my", "th", "hk", "tw", "il", "ae", "bh", "za"}

var complianceResidencyExceptionType = types.ObjectType{AttrTypes: map[string]attr.Type{"host": types.StringType, "zone": types.StringType, "note": types.StringType}}

type complianceResidencyResource struct{ base }

func newComplianceResidencyResource() resource.Resource { return &complianceResidencyResource{} }

type complianceResidencyModel struct {
	ID         types.String `tfsdk:"id"`
	Zones      types.Set    `tfsdk:"zones"`
	Exceptions types.Set    `tfsdk:"exceptions"`
}

type complianceResidencyExceptionModel struct {
	Host types.String `tfsdk:"host"`
	Zone types.String `tfsdk:"zone"`
	Note types.String `tfsdk:"note"`
}

// complianceResidencyAPI is the ComplianceResidency component.
type complianceResidencyAPI struct {
	Residency complianceResidencyBody `json:"residency"`
}

// complianceResidencyBody is the component itself (api_contract_test.go checks its fields).
type complianceResidencyBody struct {
	Zones      []string `json:"zones"`
	Exceptions []struct {
		Host string  `json:"host"`
		Zone string  `json:"zone"`
		Note *string `json:"note"`
	} `json:"exceptions"`
	Servers []struct {
		AgentID string `json:"agent_id"`
		Holds   bool   `json:"holds"`
	} `json:"servers"`
}

// complianceResidencySetAPI is setComplianceResidency's answer when no job waits for passkeys (each server's job).
type complianceResidencySetAPI struct {
	Jobs []client.JobRef `json:"jobs"`
}

func (r *complianceResidencyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compliance_residency"
}

func (r *complianceResidencyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's data residency policy (one per organisation): the zones personal data may be stored and processed in, and exact hosts allowed in a zone they cannot be proven to be in. The servers enforce it themselves and refuse any other destination. " +
			"Setting or changing it is a policy job on every server, held for approver passkeys: the provider prints the approval page and waits (one passkey approves every held job of the run), then follows each job until the server applied it. Destroying it removes the policy, through the same approved jobs. Needs an org admin and the `manage` scope (never a CI token); free on every plan.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"zones": schema.SetAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(stringvalidator.OneOf(complianceResidencyZones...))},
				MarkdownDescription: "The allowed zones (at least one): `eu`, `uk`, `ch`, `us`, `ca`, `mx`, `br`, `jp`, `kr`, `au`, `nz`, `sg`, `in`, `id`, `my`, `th`, `hk`, `tw`, `il`, `ae`, `bh`, `za`."},
			"exceptions": schema.SetNestedAttribute{
				Optional: true, Computed: true, Default: setdefault.StaticValue(types.SetValueMust(complianceResidencyExceptionType, nil)),
				Validators:          []validator.Set{setvalidator.SizeAtMost(32)},
				MarkdownDescription: "Hosts (up to 32) allowed in a zone they cannot be proven to be in; the zone must be one of `zones`. An exception never overrides a provable zone.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"host": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`), "an exact host name, lowercase")}},
					"zone": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf(complianceResidencyZones...)}},
					"note": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 300), stringvalidator.RegexMatches(regexpMust(`^[^\x00-\x1f\x7f]*$`), "one line")}, MarkdownDescription: "Why (up to 300 characters); not enforced."},
				}},
			},
		},
	}
}

func (r *complianceResidencyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m complianceResidencyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Zones.IsUnknown() || m.Exceptions.IsUnknown() || m.Exceptions.IsNull() {
		return
	}
	var zones []string
	_ = m.Zones.ElementsAs(ctx, &zones, false)
	var ex []complianceResidencyExceptionModel
	_ = m.Exceptions.ElementsAs(ctx, &ex, false)
	seen := map[string]bool{}
	for _, e := range ex {
		if e.Host.IsUnknown() || e.Zone.IsUnknown() {
			continue
		}
		if seen[e.Host.ValueString()] {
			resp.Diagnostics.AddAttributeError(path.Root("exceptions"), "A host is listed twice", e.Host.ValueString()+" has more than one exception.")
		}
		seen[e.Host.ValueString()] = true
		ok := false
		for _, z := range zones {
			ok = ok || z == e.Zone.ValueString()
		}
		if !ok && !m.Zones.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("exceptions"), "An exception's zone must be allowed", e.Host.ValueString()+": zone "+e.Zone.ValueString()+" is not in zones.")
		}
	}
}

func (r *complianceResidencyResource) set(ctx context.Context, m *complianceResidencyModel, a *complianceResidencyAPI) {
	m.ID = types.StringValue(r.c.Org + "/compliance-residency")
	zones := append([]string(nil), a.Residency.Zones...)
	sort.Strings(zones)
	m.Zones, _ = types.SetValueFrom(ctx, types.StringType, zones)
	list := make([]complianceResidencyExceptionModel, 0, len(a.Residency.Exceptions))
	for _, e := range a.Residency.Exceptions {
		list = append(list, complianceResidencyExceptionModel{Host: types.StringValue(e.Host), Zone: types.StringValue(e.Zone), Note: nullStr(e.Note)})
	}
	m.Exceptions, _ = types.SetValueFrom(ctx, complianceResidencyExceptionType, list)
}

// put sets the policy (zones empty: removes it) and waits: the held jobs' approval, then every job until it is final.
func (r *complianceResidencyResource) put(ctx context.Context, zones []string, ex []complianceResidencyExceptionModel) error {
	exceptions := make([]map[string]any, 0, len(ex))
	for _, e := range ex {
		o := map[string]any{"host": e.Host.ValueString(), "zone": e.Zone.ValueString()}
		if !e.Note.IsNull() && !e.Note.IsUnknown() {
			o["note"] = e.Note.ValueString()
		}
		exceptions = append(exceptions, o)
	}
	if zones == nil {
		zones = []string{}
	}
	var out complianceResidencySetAPI
	appr, err := r.c.Do(ctx, client.OpSetComplianceResidency, nil, map[string]any{"zones": zones, "exceptions": exceptions}, &out)
	if err != nil {
		return err
	}
	var ids []string
	if appr != nil {
		ids = appr.JobIDs()
	} else {
		for _, j := range out.Jobs {
			ids = append(ids, j.JobID)
		}
	}
	return r.c.WaitJobs(ctx, ids)
}

func (r *complianceResidencyResource) apply(ctx context.Context, m *complianceResidencyModel) error {
	var zones []string
	if d := m.Zones.ElementsAs(ctx, &zones, false); d.HasError() {
		return errorf("zones: %v", d)
	}
	sort.Strings(zones)
	var ex []complianceResidencyExceptionModel
	if !m.Exceptions.IsNull() && !m.Exceptions.IsUnknown() {
		if d := m.Exceptions.ElementsAs(ctx, &ex, false); d.HasError() {
			return errorf("exceptions: %v", d)
		}
	}
	sort.Slice(ex, func(i, j int) bool { return ex[i].Host.ValueString() < ex[j].Host.ValueString() })
	if err := r.put(ctx, zones, ex); err != nil {
		return err
	}
	var out complianceResidencyAPI
	if err := r.c.Get(ctx, client.OpGetComplianceResidency, nil, nil, &out); err != nil {
		return err
	}
	r.set(ctx, m, &out)
	return nil
}

func (r *complianceResidencyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m complianceResidencyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the residency policy failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceResidencyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m complianceResidencyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the residency policy failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *complianceResidencyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m complianceResidencyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out complianceResidencyAPI
	if err := r.c.Get(ctx, client.OpGetComplianceResidency, nil, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading the residency policy failed", err)
		return
	}
	if len(out.Residency.Zones) == 0 {
		resp.State.RemoveResource(ctx) // no policy (removed in the console): planned anew
		return
	}
	r.set(ctx, &m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete removes the policy: the same policy job on every server, approved with passkeys.
func (r *complianceResidencyResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.put(ctx, nil, nil); err != nil {
		fail(&resp.Diagnostics, "Removing the residency policy failed", err)
	}
}

func (r *complianceResidencyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
