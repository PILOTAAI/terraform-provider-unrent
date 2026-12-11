package provider

// P22 phase C (docs/terraform-v2.md §3.C): unrent_scan_gate, an environment's image scan gate and its allow-list
// (docs/scanning.md §5), as the console's Security page sets them. With the gate on, each deploy waits for a scan of
// its image and is blocked when more fixable Critical (or High) findings remain than allowed, after the allow-list; a
// failed or stale scan blocks too. Overriding a blocked deploy stays a passkey approval in the console. The resource
// owns the whole allow-list: an exception added in the console shows as drift and is removed on apply. Every exception
// expires (at most 90 days ahead); an expired one stays listed (and in the state) until it is changed or removed.
// Destroying the resource turns the gate off, puts the default thresholds back and removes every exception.

import (
	"context"
	"sort"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// src/scan/gate.ts VULN_ID.
const scanGateVulnPattern = `^(CVE-\d{4}-\d{4,7}|GHSA(-[23456789cfghjmpqrvwx]{4}){3}|[A-Z][A-Z0-9]{1,15}-[A-Za-z0-9][A-Za-z0-9:._-]{1,47})$`

var scanGateAllowType = types.ObjectType{AttrTypes: map[string]attr.Type{"vuln": types.StringType, "reason": types.StringType, "expires_at": types.StringType}}

type scanGateResource struct{ base }

func newScanGateResource() resource.Resource { return &scanGateResource{} }

type scanGateModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	ReportOnly  types.Bool   `tfsdk:"report_only"`
	MaxCritical types.Int64  `tfsdk:"max_critical"`
	MaxHigh     types.Int64  `tfsdk:"max_high"`
	Allow       types.Set    `tfsdk:"allow"`
}

type scanGateAllowModel struct {
	Vuln      types.String `tfsdk:"vuln"`
	Reason    types.String `tfsdk:"reason"`
	ExpiresAt types.String `tfsdk:"expires_at"`
}

// scanGateAPI is the ScanGate component (getScanGate and every change answer it).
type scanGateAPI struct {
	Env  string `json:"env"`
	Gate struct {
		Enabled     bool   `json:"enabled"`
		Mode        string `json:"mode"`
		MaxCritical int64  `json:"max_critical"`
		MaxHigh     int64  `json:"max_high"`
	} `json:"gate"`
	Allow []scanGateAllowAPI `json:"allow"`
}

type scanGateAllowAPI struct {
	Vuln      string `json:"vuln"`
	Reason    string `json:"reason"`
	ExpiresAt int64  `json:"expires_at"`
	Expired   bool   `json:"expired"`
}

func (r *scanGateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scan_gate"
}

func (r *scanGateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An environment's image scan gate and its allow-list (one per environment). With the gate on, each deploy waits for a scan of its image on the server and is blocked when more fixable Critical (or High) findings remain than the thresholds allow, after removing the findings on the allow-list; a failed or stale scan blocks too. " +
			"Overriding a blocked deploy stays an approver's passkey in the console. This resource owns the whole allow-list: an exception added in the console shows as drift and is removed on apply. Every exception expires, at most 90 days ahead; an expired one no longer counts and stays listed until it is changed or removed. " +
			"Destroying the resource turns the gate off, puts the thresholds back to 0 and removes every exception. Needs an admin of the environment's project and the `manage` scope (never a CI token).",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment":  schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()}},
			"enabled":      schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Deploys wait for a scan and are blocked above the thresholds. Default true."},
			"report_only":  schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Evaluate and audit scan results after deployment. Requires enabled = false. Default false."},
			"max_critical": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), Validators: []validator.Int64{int64validator.Between(0, 1000)}, MarkdownDescription: "Fixable Critical findings a deploy may have (0: none). Default 0."},
			"max_high":     schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(0), Validators: []validator.Int64{int64validator.Between(0, 1000)}, MarkdownDescription: "Fixable High findings a deploy may have. Default 0."},
			"allow": schema.SetNestedAttribute{
				Optional: true, Computed: true, Default: setdefault.StaticValue(types.SetValueMust(scanGateAllowType, nil)),
				MarkdownDescription: "Exceptions (at most 200): findings the gate does not count, by id or a CVE alias, until they expire.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"vuln":       schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(scanGateVulnPattern), "a vulnerability id such as CVE-2024-12345 or GHSA-xxxx-xxxx-xxxx")}, MarkdownDescription: "The vulnerability id: `CVE-2024-12345`, `GHSA-xxxx-xxxx-xxxx` or another database's id."},
					"reason":     schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthBetween(3, 200), stringvalidator.RegexMatches(regexpMust(`^[^\x00-\x1f\x7f]*$`), "no control characters")}, MarkdownDescription: "Why it is accepted (3–200 characters), shown in the console and the audit log."},
					"expires_at": schema.StringAttribute{Required: true, Validators: []validator.String{scanGateTimeValidator{}}, MarkdownDescription: "When the exception stops counting: an RFC 3339 time at most 90 days after it is applied, e.g. `2027-01-31T00:00:00Z`."},
				}},
			},
		},
	}
}

// scanGateTimeValidator: an RFC 3339 time (the API checks the 90 days, against its own clock).
type scanGateTimeValidator struct{}

func (scanGateTimeValidator) Description(context.Context) string { return "an RFC 3339 time" }
func (v scanGateTimeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (scanGateTimeValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.RFC3339, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid time", "expires_at must be an RFC 3339 time such as 2027-01-31T00:00:00Z")
	}
}

func scanGateInstant(s string) (int64, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

func (r *scanGateResource) entries(ctx context.Context, s types.Set) (map[string]scanGateAllowModel, error) {
	out := map[string]scanGateAllowModel{}
	if s.IsNull() || s.IsUnknown() {
		return out, nil
	}
	var list []scanGateAllowModel
	if d := s.ElementsAs(ctx, &list, false); d.HasError() {
		return nil, errorf("allow: %v", d)
	}
	for _, e := range list {
		if _, dup := out[e.Vuln.ValueString()]; dup {
			return nil, errorf("allow: %s is listed twice", e.Vuln.ValueString())
		}
		out[e.Vuln.ValueString()] = e
	}
	return out, nil
}

// set writes the API's view into m. An exception's time keeps the spelling it had (in prior) when it is the same
// instant, so "2027-01-31T01:00:00+01:00" in the configuration does not read back as drift.
func (r *scanGateResource) set(ctx context.Context, m *scanGateModel, a *scanGateAPI, prior map[string]scanGateAllowModel) {
	m.ID = types.StringValue(m.Environment.ValueString())
	m.Enabled = types.BoolValue(a.Gate.Enabled)
	m.ReportOnly = types.BoolValue(a.Gate.Mode == "report")
	m.MaxCritical = types.Int64Value(a.Gate.MaxCritical)
	m.MaxHigh = types.Int64Value(a.Gate.MaxHigh)
	sort.Slice(a.Allow, func(i, j int) bool { return a.Allow[i].Vuln < a.Allow[j].Vuln })
	list := make([]scanGateAllowModel, 0, len(a.Allow))
	for _, e := range a.Allow {
		at := time.UnixMilli(e.ExpiresAt).UTC().Format(time.RFC3339Nano)
		if p, ok := prior[e.Vuln]; ok {
			if ms, ok := scanGateInstant(p.ExpiresAt.ValueString()); ok && ms == e.ExpiresAt {
				at = p.ExpiresAt.ValueString()
			}
		}
		list = append(list, scanGateAllowModel{Vuln: types.StringValue(e.Vuln), Reason: types.StringValue(e.Reason), ExpiresAt: types.StringValue(at)})
	}
	m.Allow, _ = types.SetValueFrom(ctx, scanGateAllowType, list)
}

func (r *scanGateResource) params(env string) client.Params { return client.Params{"env": env} }

// apply makes the API match m: the gate, then each exception removed, added or changed (unchanged ones are not sent,
// so an exception's 90 days do not restart on every apply).
func (r *scanGateResource) apply(ctx context.Context, m *scanGateModel, have map[string]scanGateAllowModel) error {
	env := m.Environment.ValueString()
	want, err := r.entries(ctx, m.Allow)
	if err != nil {
		return err
	}
	var out scanGateAPI
	b := map[string]any{"enabled": m.Enabled.ValueBool(), "max_critical": m.MaxCritical.ValueInt64(), "max_high": m.MaxHigh.ValueInt64()}
	if m.ReportOnly.ValueBool() {
		if m.Enabled.ValueBool() {
			return errorf("report_only requires enabled = false")
		}
		b["mode"] = "report"
	}
	if _, err := r.c.Do(ctx, client.OpSetScanGate, r.params(env), b, &out); err != nil {
		return err
	}
	for _, v := range scanGateSortedKeys(have) {
		if _, keep := want[v]; keep {
			continue
		}
		if _, err := r.c.Do(ctx, client.OpDeleteScanGateAllow, client.Params{"env": env, "vuln": v}, nil, &out); err != nil && !client.IsNotFound(err) {
			return err
		}
	}
	for _, v := range scanGateSortedKeys(want) {
		w := want[v]
		if h, ok := have[v]; ok && h.Reason.ValueString() == w.Reason.ValueString() && scanGateSameInstant(h.ExpiresAt.ValueString(), w.ExpiresAt.ValueString()) {
			continue
		}
		body := map[string]any{"reason": w.Reason.ValueString(), "expires_at": w.ExpiresAt.ValueString()}
		if _, err := r.c.Do(ctx, client.OpSetScanGateAllow, client.Params{"env": env, "vuln": v}, body, &out); err != nil {
			return errorf("exception %s: %w", v, err)
		}
	}
	if err := r.c.Get(ctx, client.OpGetScanGate, r.params(env), nil, &out); err != nil {
		return err
	}
	r.set(ctx, m, &out, want)
	return nil
}

func scanGateSameInstant(a, b string) bool {
	x, okx := scanGateInstant(a)
	y, oky := scanGateInstant(b)
	return okx && oky && x == y
}

func scanGateSortedKeys(m map[string]scanGateAllowModel) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// remote is what the API holds now, as entries (for the diff an apply sends).
func (r *scanGateResource) remote(ctx context.Context, env string) (map[string]scanGateAllowModel, error) {
	var cur scanGateAPI
	if err := r.c.Get(ctx, client.OpGetScanGate, r.params(env), nil, &cur); err != nil {
		return nil, err
	}
	var m scanGateModel
	m.Environment = types.StringValue(env)
	r.set(ctx, &m, &cur, nil)
	return r.entries(ctx, m.Allow)
}

func (r *scanGateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m scanGateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The environment may have exceptions from the console already: this resource owns the list from now on.
	have, err := r.remote(ctx, m.Environment.ValueString())
	if err == nil {
		err = r.apply(ctx, &m, have)
	}
	if err != nil {
		fail(&resp.Diagnostics, "Setting the scan gate failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *scanGateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m scanGateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	have, err := r.remote(ctx, m.Environment.ValueString())
	if err == nil {
		err = r.apply(ctx, &m, have)
	}
	if err != nil {
		fail(&resp.Diagnostics, "Changing the scan gate failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *scanGateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m scanGateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Environment.IsNull() || m.Environment.ValueString() == "" {
		m.Environment = m.ID // after an import
	}
	var out scanGateAPI
	err := r.c.Get(ctx, client.OpGetScanGate, r.params(m.Environment.ValueString()), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the scan gate failed", err)
		return
	}
	prior, _ := r.entries(ctx, m.Allow)
	r.set(ctx, &m, &out, prior)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete turns the gate off, puts the default thresholds back and removes every exception the environment has.
func (r *scanGateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m scanGateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env := m.Environment.ValueString()
	have, err := r.remote(ctx, env)
	if client.IsNotFound(err) {
		return // the environment is gone, and its gate with it
	}
	if err == nil {
		m.Enabled, m.MaxCritical, m.MaxHigh = types.BoolValue(false), types.Int64Value(0), types.Int64Value(0)
		m.Allow = types.SetValueMust(scanGateAllowType, nil)
		err = r.apply(ctx, &m, have)
	}
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Turning the scan gate off failed", err)
	}
}

func (r *scanGateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<environment>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
}
