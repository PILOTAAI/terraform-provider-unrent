package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_acme_delegation, a zone's ACME challenge delegated to Unrent: one CNAME
// _acme-challenge.<zone> → <label>.acme.unrent.page that you create at your DNS host (record_name, record_value: e.g.
// with your DNS provider's own Terraform resource), after which a wildcard *.<zone> gets its certificate by DNS-01
// without a stored DNS credential. Unrent checks the record on a schedule; `state` says what it last saw. Developer
// work, as in the console; no job, no passkey. Checking now is imperative (the API's checkAcmeDelegation).

import (
	"context"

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

// acmeDelegationZoneRe is the API's acmezone pattern (lower case, no wildcard, no final dot).
var acmeDelegationZoneRe = regexpMust(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// acmeDelegationAPI is the AcmeDelegation component.
type acmeDelegationAPI struct {
	Zone   string `json:"zone"`
	Record struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"record"`
	State string  `json:"state"`
	Error *string `json:"error"`
	InUse bool    `json:"in_use"`
}

type acmeDelegationOut struct {
	Delegation acmeDelegationAPI `json:"delegation"`
}

type acmeDelegationResource struct{ base }

func newAcmeDelegationResource() resource.Resource { return &acmeDelegationResource{} }

type acmeDelegationModel struct {
	ID          types.String `tfsdk:"id"`
	Zone        types.String `tfsdk:"zone"`
	RecordType  types.String `tfsdk:"record_type"`
	RecordName  types.String `tfsdk:"record_name"`
	RecordValue types.String `tfsdk:"record_value"`
	State       types.String `tfsdk:"state"`
	Error       types.String `tfsdk:"error"`
}

func (r *acmeDelegationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acme_delegation"
}

func (r *acmeDelegationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An ACME challenge delegation: create the CNAME `record_name` → `record_value` at your DNS host (for example with your DNS provider's Terraform resource), and a wildcard `*.<zone>` domain then gets its certificate by DNS-01 without any DNS credential stored at Unrent. The record stays the same for the zone. Unrent checks it soon after it is added, then on a schedule; `state` says what it saw. It cannot be removed while a wildcard of the zone relies on it and no `unrent_dns_connection` covers the zone. Needs a developer.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The zone."},
			"zone": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The zone, e.g. `example.com` (it covers `*.example.com`).",
				Validators:          []validator.String{stringvalidator.RegexMatches(acmeDelegationZoneRe, "a lower-case domain name such as example.com, without *. or a final dot"), stringvalidator.LengthAtMost(230)},
			},
			"record_type":  schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`CNAME`."},
			"record_name":  schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`_acme-challenge.<zone>`."},
			"record_value": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The target: `<label>.acme.unrent.page`, unguessable and the same for this zone and organisation."},
			"state":        schema.StringAttribute{Computed: true, MarkdownDescription: "`pending` until the CNAME is seen, then `verified`."},
			"error":        schema.StringAttribute{Computed: true, MarkdownDescription: "What the last check found wrong, if anything."},
		},
	}
}

func (r *acmeDelegationResource) set(m *acmeDelegationModel, d *acmeDelegationAPI) {
	m.ID = types.StringValue(d.Zone)
	m.Zone = types.StringValue(d.Zone)
	m.RecordType = types.StringValue(d.Record.Type)
	m.RecordName = types.StringValue(d.Record.Name)
	m.RecordValue = types.StringValue(d.Record.Value)
	m.State = types.StringValue(d.State)
	m.Error = nullStr(d.Error)
}

func (r *acmeDelegationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m acmeDelegationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out acmeDelegationOut
	if _, err := r.c.Do(ctx, client.OpCreateAcmeDelegation, nil, map[string]any{"zone": m.Zone.ValueString()}, &out); err != nil {
		fail(&resp.Diagnostics, "Delegating the ACME challenge failed", err)
		return
	}
	r.set(&m, &out.Delegation)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *acmeDelegationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m acmeDelegationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out acmeDelegationOut
	err := r.c.Get(ctx, client.OpGetAcmeDelegation, client.Params{"acmezone": m.Zone.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the ACME delegation failed", err)
		return
	}
	r.set(&m, &out.Delegation)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update is never called: the only argument, zone, replaces the delegation.
func (r *acmeDelegationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m acmeDelegationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *acmeDelegationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m acmeDelegationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteAcmeDelegation, client.Params{"acmezone": m.Zone.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the ACME delegation failed", err)
	}
}

func (r *acmeDelegationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !acmeDelegationZoneRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a zone such as example.com, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("zone"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
