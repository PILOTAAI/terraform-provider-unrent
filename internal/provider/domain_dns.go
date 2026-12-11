package provider

// P22 D (docs/terraform-v2.md §3.B, deferred to phase D): unrent_domain's automatic DNS. With dns_connection_id the
// provider asks Unrent to create the records the domain check wants (the ownership TXT, then A/AAAA, or a proxied
// CNAME for a tunnel route) through that unrent_dns_connection, as the console's "Create the records" does
// (syncDomainDns), for the domain and its www; then the domain is checked again. The API refuses a connection that
// is not the one covering the domain (the longest zone that contains it), so the configuration says what really
// happens. Records are created when the domain is added, when it moves to another service (its servers may differ),
// when the connection changes, and again on the next apply after a failure (a service whose servers have not
// reported an address yet): dns_records_synced says whether the last attempt worked, and a failure is a warning that
// leaves a planned change behind, never a silently wrong state. Removing dns_connection_id leaves the records as
// they are.

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

func domainDNSConnectionIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:            true,
		MarkdownDescription: "An `unrent_dns_connection` whose zone covers this domain: Unrent creates the `records` through it (for `www` too) and checks the domain again, when the domain is added, moved to another service or given another connection. Refused unless it is the connection that covers the domain (the longest connected zone that contains it). Removing it leaves the records in place.",
		Validators:          []validator.String{stringvalidator.RegexMatches(dnsConnectionIDRe, "dnc_ and 20 hex characters")},
	}
}

func domainDNSRecordsSyncedAttribute() schema.BoolAttribute {
	return schema.BoolAttribute{
		Computed:            true,
		MarkdownDescription: "With `dns_connection_id`: whether the last attempt to create the records worked. After a failure (shown as a warning) the next plan tries again.",
	}
}

// ModifyPlan plans the records again when they are due: a new domain, a new connection, a move, or a failed attempt.
func (r *domainResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan domainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	synced := types.BoolUnknown()
	switch {
	case plan.DNSConnectionID.IsUnknown():
	case plan.DNSConnectionID.IsNull():
		synced = types.BoolNull()
	case !req.State.Raw.IsNull():
		var state domainModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		due := !plan.DNSConnectionID.Equal(state.DNSConnectionID) || !state.DNSRecordsSynced.ValueBool() ||
			!plan.Environment.Equal(state.Environment) || !plan.Service.Equal(state.Service)
		if !due {
			synced = state.DNSRecordsSynced
		}
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("dns_records_synced"), synced)...)
	if synced.IsUnknown() && !req.State.Raw.IsNull() {
		// Creating the records checks the domain again: its state may change with them.
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("state"), types.StringUnknown())...)
	}
}

// domainDNSSync creates the domain's records (and its www's) through m.DNSConnectionID; a failure is a warning.
func (r *domainResource) domainDNSSync(ctx context.Context, m *domainModel, diags *diag.Diagnostics) {
	if !known(m.DNSConnectionID) {
		m.DNSRecordsSynced = types.BoolNull()
		return
	}
	hosts := []string{m.Host.ValueString()}
	if m.WWW.ValueBool() && !strings.HasPrefix(m.Host.ValueString(), "*.") {
		hosts = append(hosts, "www."+m.Host.ValueString())
	}
	for i, h := range hosts {
		var out struct {
			Records []string `json:"records"`
			Domain  struct {
				State string `json:"state"`
			} `json:"domain"`
		}
		if _, err := r.c.Do(ctx, client.OpSyncDomainDns, client.Params{"host": h}, map[string]any{"dns_connection_id": m.DNSConnectionID.ValueString()}, &out); err != nil {
			diags.AddAttributeWarning(path.Root("dns_connection_id"), "The domain's DNS records were not created", h+": "+err.Error()+"\n\nThe domain is routed; its records are planned again on the next apply.")
			m.DNSRecordsSynced = types.BoolValue(false)
			return
		}
		if i == 0 && out.Domain.State != "" {
			m.State = types.StringValue(out.Domain.State)
		}
	}
	m.DNSRecordsSynced = types.BoolValue(true)
}
