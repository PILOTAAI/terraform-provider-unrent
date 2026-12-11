package provider

// docs/egress-addresses.md §7: unrent_service_egress — the address of one server that a service's containers leave
// from, as Service → Networking → Outbound address sets it. The setting is per (environment, service, server): each
// server offers only the addresses its own interfaces hold. Every change (set, change and clear) is the policy job
// app.egress.set: the provider prints the approval page and waits for approvers' passkeys, as unrent_port does, and
// never approves; the agent checks the setting again and refuses an address its server does not hold.
//
// The API takes the whole setting ({ ipv4, ipv6, on_missing }) and numbers it itself (the next generation, which the
// agent refuses to go back from). The provider checks the generation it refreshed against the server's before it
// sends a change, and sends the generation it just read as if_generation, which the API checks before it issues
// anything: a change made in the console in between, even in the instant between that read and the PUT, is reported
// (egress_generation_conflict), never overwritten. The API's own one-change-at-a-time rule (egress_change_pending) covers
// a change still waiting for approval. A change this resource already asked for (an apply that stopped waiting at
// approval_timeout) is waited for again rather than asked twice.

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type serviceEgressResource struct{ base }

func newServiceEgressResource() resource.Resource { return &serviceEgressResource{} }

type serviceEgressModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Service     types.String `tfsdk:"service"`
	ServerID    types.String `tfsdk:"server_id"`
	IPv4        types.String `tfsdk:"ipv4"`
	IPv6        types.String `tfsdk:"ipv6"`
	OnMissing   types.String `tfsdk:"on_missing"`
	Generation  types.Int64  `tfsdk:"generation"`
	Status      types.String `tfsdk:"status"`
	Missing     types.List   `tfsdk:"missing"`
	PendingJob  types.String `tfsdk:"pending_job_id"`
	ApproveURL  types.String `tfsdk:"approve_url"`
	// OverrideFile changes a setting an unrent.toml manages anyway (docs/config-file.md §8).
	OverrideFile types.Bool `tfsdk:"override_file"`
}

// egressSettingAPI is a setting as GET /services/{env}/{name}/egress shows it (also a pending change's setting).
type egressSettingAPI struct {
	IPv4       *string `json:"ipv4"`
	IPv6       *string `json:"ipv6"`
	OnMissing  string  `json:"on_missing"`
	Generation int64   `json:"generation"`
}

// egressServerAPI is one server of the service in the API's ServiceEgress (the fields the provider reads).
type egressServerAPI struct {
	AgentID string            `json:"agent_id"`
	Capable bool              `json:"capable"`
	Setting *egressSettingAPI `json:"setting"`
	// Gen is the generation the next change starts from (a clear or a failed change keeps it), what if_generation names;
	// nil from a control plane that does not show it.
	Gen       *int64   `json:"generation"`
	State     string   `json:"state"`
	Missing   []string `json:"missing"`
	Error     *string  `json:"error"`
	Addresses []struct {
		Address    string  `json:"address"`
		Selectable bool    `json:"selectable"`
		Why        *string `json:"why"`
	} `json:"addresses"`
	Pending *struct {
		JobID   string            `json:"job_id"`
		State   string            `json:"state"`
		Error   *string           `json:"error"`
		Setting *egressSettingAPI `json:"setting"`
	} `json:"pending"`
}

// waiting is the change of this server that is waiting for approval or running, if any.
func (s *egressServerAPI) waiting() (job string, setting *egressSettingAPI, ok bool) {
	if p := s.Pending; p != nil && (p.State == "pending_approval" || p.State == "running") {
		return p.JobID, p.Setting, true
	}
	return "", nil, false
}

// generation is the server's latest generation (the API numbers a change when it is asked for): 0 without a setting.
func (s *egressServerAPI) generation() int64 {
	if s.Gen != nil {
		return *s.Gen
	}
	if s.Setting != nil {
		return s.Setting.Generation
	}
	return 0
}

// egressWant is a setting in canonical form (nil: the default route in that family).
type egressWant struct {
	IPv4, IPv6 *string
	OnMissing  string
	// Override sends override_file: a setting an unrent.toml manages changes anyway (audited; drift until the file
	// applies again). Not part of the setting: same() ignores it.
	Override bool
}

func (w egressWant) cleared() bool { return w.IPv4 == nil && w.IPv6 == nil }

func (w egressWant) same(s *egressSettingAPI) bool {
	if s == nil {
		return w.cleared()
	}
	eq := func(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
	return eq(w.IPv4, s.IPv4) && eq(w.IPv6, s.IPv6) && (w.cleared() || w.OnMissing == s.OnMissing)
}

func (w egressWant) String() string {
	f := func(p *string) string {
		if p == nil {
			return "the default route"
		}
		return *p
	}
	return fmt.Sprintf("ipv4 %s, ipv6 %s, on_missing %s", f(w.IPv4), f(w.IPv6), w.OnMissing)
}

// egressCanonical is an outbound address in the API's canonical text (Go's netip form, RFC 5952 for IPv6; the
// agent's egressaddr.Parse and packages/schemas/src/egress-addresses.mjs agree), so 2001:DB8::1 is sent, and kept
// in the state, as the same address as 2001:db8::1. A zone, an IPv4-mapped IPv6 address or the other family is an
// error.
func egressCanonical(family int, s string) (string, error) {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return "", fmt.Errorf("%q is not an IPv%d address", s, family)
	}
	if a.Zone() != "" {
		return "", fmt.Errorf("%q has a zone (%%%s): an outbound address is a server's own address, with none", s, a.Zone())
	}
	switch {
	case family == 4 && !a.Is4():
		return "", fmt.Errorf("%q is not an IPv4 address (an IPv6 address goes in ipv6)", s)
	case family == 6 && (!a.Is6() || a.Is4In6()):
		return "", fmt.Errorf("%q is not an IPv6 address of its own (an IPv4 address goes in ipv4, not IPv4-mapped)", s)
	}
	return a.String(), nil
}

type egressAddrValidator struct{ family int }

func (v egressAddrValidator) Description(context.Context) string {
	return fmt.Sprintf("an IPv%d address of the server (no zone)", v.family)
}
func (v egressAddrValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (v egressAddrValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	if _, err := egressCanonical(v.family, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid outbound address", err.Error())
	}
}

func (r *serviceEgressResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_egress"
}

func (r *serviceEgressResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The address of one server that a service's containers leave from to the internet (Service → Networking → Outbound address): an address a partner API allowlists, or separate addresses for mail and the rest. The setting is per server: each server only offers the addresses its own interfaces hold (see the console for each server's selectable addresses and why others are not), so a service on several servers needs one resource per server. Every change is a policy job (app.egress.set): the provider prints the approval page and waits for approvers' passkeys (one per run with change sets), and never approves; the server's agent checks the address again and refuses one it does not hold. Destroying it is a policy job too: the service leaves by the server's default route again. Needs an admin of the environment. A change made in the console shows as drift; one made between the refresh and the apply is reported, and nothing is sent. While the address is not on the server (DHCP, a floating IP moved), a refresh warns and `status` says `blocked` or `fallback`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`<environment>/<service>/<server_id>`.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()},
				MarkdownDescription: "The service's environment.",
			},
			"service": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{nameValidator()},
				MarkdownDescription: "The service (it may be set before the service's first deploy on that server).",
			},
			"server_id": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()},
				MarkdownDescription: "The server (`agt_…`, see the `unrent_servers` data source); the service must run on it.",
			},
			"ipv4": schema.StringAttribute{
				Optional: true, Validators: []validator.String{egressAddrValidator{4}},
				MarkdownDescription: "An IPv4 address this server reported as selectable. Unset: IPv4 leaves by the default route.",
			},
			"ipv6": schema.StringAttribute{
				Optional: true, Validators: []validator.String{egressAddrValidator{6}},
				MarkdownDescription: "An IPv6 address this server reported as selectable, in any spelling (it is sent in canonical form: `2001:DB8::1` and `2001:db8::1` are the same address). Unset: IPv6 leaves by the default route. At least one of `ipv4` and `ipv6` is set (with neither, remove the resource).",
			},
			"on_missing": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("block"), Validators: []validator.String{stringvalidator.OneOf("block", "default")},
				MarkdownDescription: "What happens while the address is not on the server: `block` (default: no outbound traffic to public destinations, nothing leaves from an address that is now someone else's) or `default` (the server's default route until it is back).",
			},
			"generation": schema.Int64Attribute{Computed: true, MarkdownDescription: "The setting's generation on this server (the API numbers each change; the agent never goes back)."},
			"status":     computed("The setting's state on the server: `active`, `fallback` (the address is missing: leaving by the default route), `blocked` (the address is missing: no outbound traffic), `error`, or `pending_report` (applied, not reported yet)."),
			"missing": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "The chosen addresses the server does not hold right now.",
			},
			"pending_job_id": computed("A change of this setting that waits or runs (asked for in the console, or by an apply that stopped waiting for it), if any; the next apply that wants the same setting waits for it instead of asking again."),
			"approve_url":    computed("The page of that change in the console while it waits."),
			"override_file":  overrideFileAttribute(),
		},
	}
}

func (r *serviceEgressResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m serviceEgressModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.IPv4.IsNull() && m.IPv6.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("ipv4"), "Choose an outbound address",
			"ipv4 and ipv6 are both unset: the service would leave by the server's default route, which is what having no unrent_service_egress means. Set ipv4, ipv6 or both; to clear the setting, remove the resource (destroying it clears it, after approval).")
	}
}

// want is the planned setting in canonical form.
func (m *serviceEgressModel) want() (egressWant, error) {
	w := egressWant{OnMissing: m.OnMissing.ValueString(), Override: overrides(m.OverrideFile)}
	if w.OnMissing == "" {
		w.OnMissing = "block"
	}
	for _, f := range []struct {
		v      types.String
		family int
		dst    **string
	}{{m.IPv4, 4, &w.IPv4}, {m.IPv6, 6, &w.IPv6}} {
		if !known(f.v) {
			continue
		}
		c, err := egressCanonical(f.family, f.v.ValueString())
		if err != nil {
			return w, err
		}
		*f.dst = &c
	}
	return w, nil
}

// server reads env/service's outbound addresses and returns this server's (nil when the service does not run on it).
func (r *serviceEgressResource) server(ctx context.Context, env, service, agent string) (*egressServerAPI, error) {
	var v struct {
		Servers []egressServerAPI `json:"servers"`
	}
	if err := r.c.Get(ctx, client.OpGetNetworkServiceEgress, client.Params{"env": env, "name": service}, nil, &v); err != nil {
		return nil, err
	}
	for i := range v.Servers {
		if v.Servers[i].AgentID == agent {
			return &v.Servers[i], nil
		}
	}
	return nil, nil
}

// egressConflictError: the setting changed on the server after the plan's refresh (in the console, or with the MCP
// tool). Nothing was sent.
type egressConflictError struct {
	Resource      string
	Planned, Now  int64
	Current, Want string
}

func (e *egressConflictError) Error() string {
	return fmt.Sprintf("the outbound address of %s changed after this plan was made: the plan was made at generation %d, and the server is at generation %d now (%s), set in the console or with the MCP tool in between. Nothing was sent: run plan again to see the change, then apply (which sets %s).",
		e.Resource, e.Planned, e.Now, e.Current, e.Want)
}

// egressPendingError: another change of this setting waits for approval or runs; one change waits at a time.
type egressPendingError struct {
	Resource, Job, URL, Other string
}

func (e *egressPendingError) Error() string {
	where := ""
	if e.URL != "" {
		where = " at " + e.URL
	}
	return fmt.Sprintf("another change of the outbound address of %s is waiting for approval or running (job %s: %s), and one change waits at a time. Approve or reject it%s, or let it expire, then apply again. Nothing was sent.",
		e.Resource, e.Job, e.Other, where)
}

func settingText(s *egressSettingAPI) string {
	if s == nil {
		return "no setting: the default route"
	}
	return egressWant{IPv4: s.IPv4, IPv6: s.IPv6, OnMissing: s.OnMissing}.String()
}

// change makes the server's setting want: nothing when it already is; the waiting change when that is want (an
// earlier apply asked for it); otherwise a new app.egress.set, waited for through its approval and its run. With
// planned (an update's refreshed generation), a different generation on the server is a conflict and nothing is sent.
// It returns the server as it is afterwards.
func (r *serviceEgressResource) change(ctx context.Context, env, service, agent string, w egressWant, planned *int64) (*egressServerAPI, error) {
	label := fmt.Sprintf("%s/%s on %s", env, service, agent)
	s, err := r.server(ctx, env, service, agent)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, &client.Error{Op: client.OpGetNetworkServiceEgress.ID, Status: 404, Message: fmt.Sprintf("not found: %s/%s does not run on server %s (each server leaves from its own addresses: add the server to the service first)", env, service, agent)}
	}
	job, other, waiting := s.waiting()
	if waiting && (other == nil || !w.same(other)) {
		e := &egressPendingError{Resource: label, Job: job, Other: settingText(other)}
		var j client.Job
		if r.c.Get(ctx, client.OpGetJob, client.Params{"job": job}, nil, &j) == nil {
			e.URL = j.ApproveURL
		}
		return nil, e
	}
	if planned != nil && s.generation() != *planned && !waiting {
		return nil, &egressConflictError{Resource: label, Planned: *planned, Now: s.generation(), Current: settingText(s.Setting), Want: w.String()}
	}
	if waiting {
		// An earlier apply asked for exactly this (and stopped waiting at approval_timeout): wait for it again.
		if err := r.c.WaitJobs(ctx, []string{job}); err != nil {
			return nil, egressJobErr(err)
		}
	} else if !w.same(s.Setting) {
		// if_generation: the API issues the change only if the server is still at the generation just read, so a console
		// change that lands between this read and the PUT is refused (egress_generation_conflict), never overwritten.
		body := map[string]any{"ipv4": w.IPv4, "ipv6": w.IPv6, "on_missing": w.OnMissing, "if_generation": s.generation()}
		if w.Override {
			body["override_file"] = true
		}
		var out struct {
			JobID string `json:"job_id"`
		}
		appr, err := r.c.Do(ctx, client.OpSetNetworkServiceEgress, client.Params{"env": env, "name": service, "agent": agent}, body, &out)
		var ae *client.Error
		if errors.As(err, &ae) && ae.Status == 409 && ae.File != nil {
			return nil, fmt.Errorf("the outbound address of %s: %s", label, fileOwnedDetail(ae.File))
		}
		if errors.As(err, &ae) && ae.Status == 409 && strings.HasPrefix(ae.Message, "egress_generation_conflict") {
			planned := s.generation()
			now, cur := planned+1, "changed"
			if fresh, ferr := r.server(ctx, env, service, agent); ferr == nil && fresh != nil {
				now, cur = fresh.generation(), settingText(fresh.Setting)
			}
			return nil, &egressConflictError{Resource: label, Planned: planned, Now: now, Current: cur, Want: w.String()}
		}
		if err != nil {
			return nil, err
		}
		ids := []string{out.JobID}
		if appr != nil {
			ids = appr.JobIDs()
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return nil, egressJobErr(err)
		}
	}
	return r.server(ctx, env, service, agent)
}

// egressJobErr words an app.egress.set the agent did not apply: it refuses before anything changes, with its reason.
func egressJobErr(err error) error {
	var je *client.JobError
	if !errors.As(err, &je) || je.State == "" || strings.HasPrefix(je.Detail, "not final within") {
		return err
	}
	why := je.Detail
	if why == "" {
		why = "no reason given (see the job in the console)"
	}
	return fmt.Errorf("the server's agent did not apply the outbound address (job %s %s): %s. The setting in force is unchanged (the agent refuses before it changes anything)", je.JobID, je.State, why)
}

// fill sets the computed attributes, and in read also the setting, from the server as the API shows it.
func (r *serviceEgressResource) fill(ctx context.Context, m *serviceEgressModel, s *egressServerAPI, read bool, diags *diag.Diagnostics) {
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Service.ValueString() + "/" + m.ServerID.ValueString())
	if read && s.Setting != nil {
		// What the agent applied. An address keeps its spelling in the state while it is the same address.
		keep := func(prior types.String, family int, api *string) types.String {
			if api == nil {
				return types.StringNull()
			}
			if known(prior) {
				if c, err := egressCanonical(family, prior.ValueString()); err == nil && c == *api {
					return prior
				}
			}
			return types.StringValue(*api)
		}
		m.IPv4 = keep(m.IPv4, 4, s.Setting.IPv4)
		m.IPv6 = keep(m.IPv6, 6, s.Setting.IPv6)
		m.OnMissing = types.StringValue(s.Setting.OnMissing)
	}
	m.Generation = types.Int64Value(s.generation())
	m.Status = types.StringValue(s.State)
	missing := s.Missing
	if missing == nil {
		missing = []string{}
	}
	l, d := types.ListValueFrom(ctx, types.StringType, missing)
	diags.Append(d...)
	m.Missing = l
	m.PendingJob, m.ApproveURL = types.StringNull(), types.StringNull()
	if job, _, ok := s.waiting(); ok {
		m.PendingJob = types.StringValue(job)
		var j client.Job
		if err := r.c.Get(ctx, client.OpGetJob, client.Params{"job": job}, nil, &j); err == nil && j.ApproveURL != "" {
			m.ApproveURL = types.StringValue(j.ApproveURL)
		}
	}
	if !read {
		return
	}
	label := fmt.Sprintf("%s/%s on %s", m.Environment.ValueString(), m.Service.ValueString(), m.ServerID.ValueString())
	switch s.State {
	case "blocked", "fallback":
		what := "no outbound traffic to public destinations leaves it (on_missing = block)"
		if s.State == "fallback" {
			what = "it leaves by the server's default route until the address is back (on_missing = default); partners that allowlist the chosen address will refuse it"
		}
		gone := strings.Join(missing, ", ")
		if gone == "" {
			gone = "The chosen address"
		}
		diags.AddWarning("Outbound address missing on the server: "+label,
			fmt.Sprintf("%s is not on the server any more (DHCP, a floating IP moved, an interface down), so %s. Put the address back on the server, or choose another one.", gone, what))
	case "error":
		e := "the agent could not keep its outbound address table"
		if s.Error != nil && *s.Error != "" {
			e = *s.Error
		}
		diags.AddWarning("Outbound address not enforced: "+label, e+". Its traffic to public destinations is dropped while it lasts; check the server's agent log.")
	}
	if !m.PendingJob.IsNull() {
		where := "in the console (Approvals)"
		if !m.ApproveURL.IsNull() {
			where = "at " + m.ApproveURL.ValueString()
		}
		diags.AddWarning("Outbound address change waiting: "+label, fmt.Sprintf("Job %s changes this setting once approvers approve it %s and the server applies it; until then the applied setting stays in force.", m.PendingJob.ValueString(), where))
	}
}

func (r *serviceEgressResource) apply(ctx context.Context, m *serviceEgressModel, planned *int64, diags *diag.Diagnostics, summary string) {
	w, err := m.want()
	if err != nil {
		diags.AddError(summary, err.Error())
		return
	}
	s, err := r.change(ctx, m.Environment.ValueString(), m.Service.ValueString(), m.ServerID.ValueString(), w, planned)
	if err == nil && s == nil {
		err = fmt.Errorf("%s/%s no longer runs on server %s", m.Environment.ValueString(), m.Service.ValueString(), m.ServerID.ValueString())
	}
	if err != nil {
		var ce *egressConflictError
		var pe *egressPendingError
		switch {
		case errors.As(err, &ce):
			diags.AddError("Changed in the meantime: "+summary, err.Error())
		case errors.As(err, &pe):
			diags.AddError("Another change is waiting: "+summary, err.Error())
		default:
			fail(diags, summary, err)
		}
		return
	}
	r.fill(ctx, m, s, false, diags)
}

func (r *serviceEgressResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serviceEgressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &m, nil, &resp.Diagnostics, "Setting the outbound address failed")
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceEgressResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serviceEgressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.server(ctx, m.Environment.ValueString(), m.Service.ValueString(), m.ServerID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx) // the service is gone
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the outbound address failed", err)
		return
	}
	if s == nil || s.Setting == nil {
		// The service no longer runs on that server, or the setting was cleared outside Terraform: planned again.
		resp.State.RemoveResource(ctx)
		return
	}
	r.fill(ctx, &m, s, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceEgressResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior serviceEgressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var planned *int64
	if known(prior.Generation) {
		g := prior.Generation.ValueInt64()
		planned = &g
	}
	r.apply(ctx, &m, planned, &resp.Diagnostics, "Changing the outbound address failed")
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceEgressResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serviceEgressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	om := m.OnMissing.ValueString()
	if om == "" {
		om = "block"
	}
	_, err := r.change(ctx, m.Environment.ValueString(), m.Service.ValueString(), m.ServerID.ValueString(), egressWant{OnMissing: om, Override: overrides(m.OverrideFile)}, nil)
	if err != nil && !client.IsNotFound(err) {
		var pe *egressPendingError
		if errors.As(err, &pe) {
			resp.Diagnostics.AddError("Another change is waiting: clearing the outbound address failed", err.Error())
			return
		}
		fail(&resp.Diagnostics, "Clearing the outbound address failed", err)
	}
}

func (r *serviceEgressResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	const format = "<environment>/<service>/<server_id>"
	p := splitID(req.ID, 3, format, &resp.Diagnostics)
	if p == nil {
		return
	}
	if !envRe.MatchString(p[0]) || !nameRe.MatchString(p[1]) || !agentRe.MatchString(p[2]) {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("expected %s (a server id is agt_…), got %q", format, req.ID))
		return
	}
	for k, v := range map[string]string{"environment": p[0], "service": p[1], "server_id": p[2], "id": req.ID} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), v)...)
	}
}
