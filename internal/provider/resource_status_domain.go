package provider

// P22 C (docs/terraform-v2.md §3.C): unrent_status_domain, the status page served on one of the organisation's own
// names (addStatusDomain, routes-status.ts; at most three per page). Creating it answers pending with the DNS records
// to create (the ownership TXT record and a CNAME to status-<slug>.unrent.page), e.g. with the DNS provider's own
// Terraform resources from `records`; Unrent checks them on its own schedule, claims the name for this organisation
// and has Cloudflare issue its certificate (provisioning, then active). The provider does not wait for that: the
// records usually come from the same configuration, after this resource. Destroy releases the name.

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The status page's own rule (src/status/status-do.ts HOST): a domain name, no wildcard.
var statusDomainHostRe = regexpMust(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// statusDomainAPI is the StatusDomain component.
type statusDomainAPI struct {
	Host    string   `json:"host"`
	State   string   `json:"state"`
	Reasons []string `json:"reasons"`
	Records []struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"records"`
}

type statusDomainResource struct{ base }

func newStatusDomainResource() resource.Resource { return &statusDomainResource{} }

type statusDomainModel struct {
	ID      types.String `tfsdk:"id"`
	Host    types.String `tfsdk:"host"`
	State   types.String `tfsdk:"state"`
	Reasons types.List   `tfsdk:"reasons"`
	Records types.List   `tfsdk:"records"`
}

func (r *statusDomainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_domain"
}

func (r *statusDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The status page (`unrent_status_page`, which needs its `slug` first) served on one of your own names, at most three per page. " +
			"It starts `pending` with the DNS `records` to create: a TXT record proving ownership and a CNAME to `status-<slug>.unrent.page` (DNS only, not proxied). " +
			"Unrent checks them on its own schedule (every few minutes at first), then claims the name for this organisation and has its certificate issued: `provisioning`, then `active`. " +
			"The provider does not wait for that, so the records can come from the same configuration. A name whose ownership record stays missing is released (`failed`); fix the record and check it again in the console or with `POST …/status-page/domains/{host}/check`. " +
			"A name a service, a trust page or another organisation uses is refused. Destroy releases the name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The host."},
			"host": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "A lower-case domain name such as `status.example.com` (no wildcard; not an unrent.dev or unrent.page name).",
				Validators: []validator.String{stringvalidator.LengthAtMost(253), stringvalidator.RegexMatches(statusDomainHostRe, "a lower-case domain name such as status.example.com (no wildcard)")}},
			"state":   schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`pending`, `provisioning`, `active` or `failed`."},
			"reasons": schema.ListAttribute{Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}, MarkdownDescription: "What is still missing, as of the last check."},
			"records": schema.ListAttribute{Computed: true, ElementType: recordType, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()}, MarkdownDescription: "The DNS records to create: `{ type, name, value }`, the ownership TXT record then the CNAME."},
		},
	}
}

func (r *statusDomainResource) set(ctx context.Context, m *statusDomainModel, d *statusDomainAPI) {
	m.ID = types.StringValue(d.Host)
	m.Host = types.StringValue(d.Host)
	m.State = types.StringValue(d.State)
	m.Reasons, _ = types.ListValueFrom(ctx, types.StringType, append([]string{}, d.Reasons...))
	recs := make([]attr.Value, 0, len(d.Records))
	for _, x := range d.Records {
		recs = append(recs, types.ObjectValueMust(recordType.AttrTypes, map[string]attr.Value{"type": types.StringValue(x.Type), "name": types.StringValue(x.Name), "value": types.StringValue(x.Value)}))
	}
	m.Records = types.ListValueMust(recordType, recs)
}

func (r *statusDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m statusDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var d statusDomainAPI
	if _, err := r.c.Do(ctx, client.OpAddStatusDomain, nil, map[string]any{"host": m.Host.ValueString()}, &d); err != nil {
		fail(&resp.Diagnostics, "Adding the status page's domain failed", err)
		return
	}
	r.set(ctx, &m, &d)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *statusDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m statusDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var d statusDomainAPI
	err := r.c.Get(ctx, client.OpGetStatusDomain, client.Params{"host": m.Host.ValueString()}, nil, &d)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the status page's domain failed", err)
		return
	}
	r.set(ctx, &m, &d)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update is never called: the host is the only setting and changing it replaces the domain.
func (r *statusDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m statusDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *statusDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m statusDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.c.Do(ctx, client.OpRemoveStatusDomain, client.Params{"host": m.Host.ValueString()}, nil, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the status page's domain failed", err)
	}
}

func (r *statusDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !statusDomainHostRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("expected the domain's host (status.example.com), got %q", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("host"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
