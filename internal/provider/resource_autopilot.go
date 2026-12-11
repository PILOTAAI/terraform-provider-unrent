package provider

// P22 phase C (docs/terraform-v2.md §3.C): unrent_autopilot, an environment's patch autopilot (docs/autopilot.md):
// unattended patching, its scope and rollout (soak time, wave size) and the weekly reboot window, as the console's
// Autopilot settings set them.
//
// The reboot window set here is the control plane's schedule. A reboot inside it still waits for approver passkeys
// unless the window is also signed into each server's local policy (security §11). With sign_reboot_window = true
// the provider asks for exactly that, as the console's "Sign the window on the servers" does: one
// policy.reboot.window.set per server of the environment that does not hold the window yet, each held for approver
// passkeys. The provider prints the approval page and waits (approval_timeout); it never approves, and nothing changes
// on a server until approvers sign. A server that later joins the environment, or holds another window, reads back as
// sign_reboot_window = false, so the next plan shows the signing again. Without a window, sign_reboot_window = true
// removes any signed window from the servers (the same held policy job with an empty window).
//
// Resuming reboots halted after a failed reboot, audits, patch runs and reboots themselves are actions: they stay in
// the console, CLI and MCP. Destroying the resource puts the defaults back (attended, security updates, 600 s soak,
// waves of 2, no window) and, with sign_reboot_window = true, removes the signed window from the servers (held for
// passkeys too).

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// src/autopilot/do.ts DEFAULT_SETTINGS (what a destroy puts back).
const (
	autopilotDefaultScope    = "security"
	autopilotDefaultSoak     = 600
	autopilotDefaultWaveSize = 2
)

// Date.getUTCDay() order, as the API normalises a window's days.
var autopilotDays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

var autopilotWindowType = map[string]attr.Type{"days": types.SetType{ElemType: types.StringType}, "start_hour": types.Int64Type, "duration_hours": types.Int64Type}
var autopilotObjectOptions = basetypes.ObjectAsOptions{}

var autopilotServerType = types.ObjectType{AttrTypes: map[string]attr.Type{"server_id": types.StringType, "name": types.StringType, "state": types.StringType}}

type autopilotResource struct{ base }

func newAutopilotResource() resource.Resource { return &autopilotResource{} }

type autopilotModel struct {
	ID                 types.String `tfsdk:"id"`
	Environment        types.String `tfsdk:"environment"`
	Unattended         types.Bool   `tfsdk:"unattended"`
	Scope              types.String `tfsdk:"scope"`
	SoakSeconds        types.Int64  `tfsdk:"soak_seconds"`
	WaveSize           types.Int64  `tfsdk:"wave_size"`
	RebootWindow       types.Object `tfsdk:"reboot_window"`
	SignRebootWindow   types.Bool   `tfsdk:"sign_reboot_window"`
	RebootWindowSigned types.Bool   `tfsdk:"reboot_window_signed"`
	RebootWindowLabel  types.String `tfsdk:"reboot_window_label"`
	Servers            types.List   `tfsdk:"servers"`
}

type autopilotWindowModel struct {
	Days          types.Set   `tfsdk:"days"`
	StartHour     types.Int64 `tfsdk:"start_hour"`
	DurationHours types.Int64 `tfsdk:"duration_hours"`
}

type autopilotWindowAPI struct {
	Days      []string `json:"days"`
	StartHour int64    `json:"start_hour"`
	DurationH int64    `json:"duration_h"`
}

// autopilotSettingsAPI is the AutopilotSettings component (the fields the provider reads).
type autopilotSettingsAPI struct {
	Env                 string              `json:"env"`
	Unattended          bool                `json:"unattended"`
	Scope               string              `json:"scope"`
	SoakS               int64               `json:"soak_s"`
	WaveSize            int64               `json:"wave_size"`
	RebootWindow        *autopilotWindowAPI `json:"reboot_window"`
	RebootWindowLabel   *string             `json:"reboot_window_label"`
	RebootWindowServers []struct {
		AgentID string `json:"agent_id"`
		Server  string `json:"server"`
		State   string `json:"state"`
	} `json:"reboot_window_servers"`
	RebootWindowSigned bool `json:"reboot_window_signed"`
}

// autopilotSignAPI is the AutopilotRebootWindowSign component (a 201: nothing was held).
type autopilotSignAPI struct {
	Jobs []struct {
		JobID string `json:"job_id"`
	} `json:"jobs"`
	Unchanged   []string `json:"unchanged"`
	UpdateAgent []string `json:"update_agent"`
}

func (r *autopilotResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_autopilot"
}

func (r *autopilotResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An environment's patch autopilot (one per environment): unattended patching, which updates, how a run rolls out, and the weekly reboot window (UTC). " +
			"The window is when reboots are scheduled; a reboot in it still waits for approver passkeys unless the window is also signed into each server's local policy. `sign_reboot_window = true` asks for that: one `policy.reboot.window.set` per server that does not hold the window yet, each a policy job held for approver passkeys exactly as in the console. The provider prints the approval page and waits (`approval_timeout`); it never approves. " +
			"A server that later joins the environment, or holds another window, reads back as `sign_reboot_window = false`, so the next plan signs again. A server holds one window: environments that share servers should share a window. " +
			"Resuming halted reboots, audits, patch runs and reboots are actions and stay in the console, CLI and MCP. Destroying the resource puts the defaults back (attended, security updates, 600 s soak, waves of 2, no window) and, with `sign_reboot_window = true`, removes the signed window from the servers (held for passkeys too). Needs an admin of the environment's project and the `manage` scope (never a CI token).",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment":  schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{envValidator()}},
			"unattended":   schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Patch runs start by themselves at night (reboots inside the window). Default false: an admin starts them."},
			"scope":        schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(autopilotDefaultScope), Validators: []validator.String{stringvalidator.OneOf("security", "all")}, MarkdownDescription: "Which updates: `security` (default) or `all`."},
			"soak_seconds": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(autopilotDefaultSoak), Validators: []validator.Int64{int64validator.Between(0, 86400)}, MarkdownDescription: "Seconds a wave runs healthy before the next one starts (0–86400). Default 600."},
			"wave_size":    schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(autopilotDefaultWaveSize), Validators: []validator.Int64{int64validator.Between(1, 10)}, MarkdownDescription: "Servers patched at once after the canary (1–10). Default 2."},
			"reboot_window": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "The weekly reboot window, in UTC. Unset: none (pending reboots are not scheduled).",
				Attributes: map[string]schema.Attribute{
					"days": schema.SetAttribute{
						Required: true, ElementType: types.StringType,
						Validators:          []validator.Set{setvalidator.SizeBetween(1, 7), setvalidator.ValueStringsAre(stringvalidator.OneOf(autopilotDays...))},
						MarkdownDescription: "Days it opens: `sun`, `mon`, `tue`, `wed`, `thu`, `fri`, `sat`.",
					},
					"start_hour":     schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(0, 23)}, MarkdownDescription: "Hour it opens, 0–23 UTC."},
					"duration_hours": schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 12)}, MarkdownDescription: "How long it stays open, 1–12 hours."},
				},
			},
			"sign_reboot_window": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Sign the window (or, without one, its removal) into each server's local policy, so a reboot inside it needs no passkey. Each server's change is a policy job held for approver passkeys; apply waits for them. Default false: the servers' signed windows are left as they are.",
			},
			"reboot_window_signed": schema.BoolAttribute{Computed: true, MarkdownDescription: "Every server of the environment holds the window in its signed policy."},
			"reboot_window_label":  schema.StringAttribute{Computed: true, MarkdownDescription: "The window as the console shows it, e.g. `Sun, Wed 03:00–05:00 UTC`."},
			"servers": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Each server of the environment and whether its signed policy holds the window: `signed`, `not_signed`, `differs` (another window) or `update_agent` (too old to hold one).",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"server_id": schema.StringAttribute{Computed: true},
					"name":      schema.StringAttribute{Computed: true},
					"state":     schema.StringAttribute{Computed: true},
				}},
			},
		},
	}
}

func (r *autopilotResource) params(env string) client.Params { return client.Params{"env": env} }

// window is the configured window for the API (nil: none).
func (r *autopilotResource) window(ctx context.Context, o types.Object) (*autopilotWindowAPI, error) {
	if o.IsNull() || o.IsUnknown() {
		return nil, nil
	}
	var w autopilotWindowModel
	if d := o.As(ctx, &w, autopilotObjectOptions); d.HasError() {
		return nil, errorf("reboot_window: %v", d)
	}
	var days []string
	if d := w.Days.ElementsAs(ctx, &days, false); d.HasError() {
		return nil, errorf("reboot_window.days: %v", d)
	}
	return &autopilotWindowAPI{Days: autopilotSortDays(days), StartHour: w.StartHour.ValueInt64(), DurationH: w.DurationHours.ValueInt64()}, nil
}

func autopilotSortDays(days []string) []string {
	idx := map[string]int{}
	for i, d := range autopilotDays {
		idx[d] = i
	}
	out := append([]string{}, days...)
	sort.Slice(out, func(i, j int) bool { return idx[out[i]] < idx[out[j]] })
	return out
}

// needsSigning: a server that should hold what is configured (the window, or none) and does not. A server whose agent
// is too old cannot hold one, so it never counts.
func autopilotNeedsSigning(a *autopilotSettingsAPI) bool {
	for _, s := range a.RebootWindowServers {
		if s.State == "differs" || (a.RebootWindow != nil && s.State == "not_signed") {
			return true
		}
	}
	return false
}

// set writes the API's view into m. sign_reboot_window keeps its value unless readBack and a server needs signing.
func (r *autopilotResource) set(ctx context.Context, m *autopilotModel, a *autopilotSettingsAPI, readBack bool) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(m.Environment.ValueString())
	m.Unattended = types.BoolValue(a.Unattended)
	m.Scope = types.StringValue(a.Scope)
	m.SoakSeconds = types.Int64Value(a.SoakS)
	m.WaveSize = types.Int64Value(a.WaveSize)
	if a.RebootWindow == nil {
		m.RebootWindow = types.ObjectNull(autopilotWindowType)
	} else {
		days, d := types.SetValueFrom(ctx, types.StringType, a.RebootWindow.Days)
		diags.Append(d...)
		o, d := types.ObjectValue(autopilotWindowType, map[string]attr.Value{"days": days, "start_hour": types.Int64Value(a.RebootWindow.StartHour), "duration_hours": types.Int64Value(a.RebootWindow.DurationH)})
		diags.Append(d...)
		m.RebootWindow = o
	}
	if m.SignRebootWindow.IsNull() || m.SignRebootWindow.IsUnknown() {
		m.SignRebootWindow = types.BoolValue(false)
	}
	if readBack && m.SignRebootWindow.ValueBool() && autopilotNeedsSigning(a) {
		m.SignRebootWindow = types.BoolValue(false) // the next plan shows the signing again
	}
	m.RebootWindowSigned = types.BoolValue(a.RebootWindowSigned)
	m.RebootWindowLabel = nullStr(a.RebootWindowLabel)
	servers := make([]attr.Value, 0, len(a.RebootWindowServers))
	for _, s := range a.RebootWindowServers {
		o, d := types.ObjectValue(autopilotServerType.AttrTypes, map[string]attr.Value{"server_id": types.StringValue(s.AgentID), "name": types.StringValue(s.Server), "state": types.StringValue(s.State)})
		diags.Append(d...)
		servers = append(servers, o)
	}
	l, d := types.ListValue(autopilotServerType, servers)
	diags.Append(d...)
	m.Servers = l
	return diags
}

// put saves the settings, then (sign) asks the servers to hold exactly that window and waits for the approvals.
func (r *autopilotResource) put(ctx context.Context, m *autopilotModel, diags *diag.Diagnostics) error {
	env := m.Environment.ValueString()
	w, err := r.window(ctx, m.RebootWindow)
	if err != nil {
		return err
	}
	var win any
	if w != nil {
		win = w
	}
	b := map[string]any{"unattended": m.Unattended.ValueBool(), "scope": m.Scope.ValueString(), "soak_s": m.SoakSeconds.ValueInt64(), "wave_size": m.WaveSize.ValueInt64(), "reboot_window": win}
	if _, err := r.c.Do(ctx, client.OpSetAutopilotSettings, r.params(env), b, nil); err != nil {
		return err
	}
	if m.SignRebootWindow.ValueBool() {
		if err := r.sign(ctx, env, w == nil, diags); err != nil {
			return err
		}
	}
	var out autopilotSettingsAPI
	if err := r.c.Get(ctx, client.OpGetAutopilotSettings, r.params(env), nil, &out); err != nil {
		return err
	}
	diags.Append(r.set(ctx, m, &out, false)...)
	return nil
}

// sign asks every server of the environment to hold the window (clear: none). The jobs are policy jobs held for
// approver passkeys: the client prints the approval page and waits; then each job is followed until it is done.
func (r *autopilotResource) sign(ctx context.Context, env string, clear bool, diags *diag.Diagnostics) error {
	var out autopilotSignAPI
	appr, err := r.c.Do(ctx, client.OpSignAutopilotRebootWindow, r.params(env), map[string]any{"clear": clear}, &out)
	var ae *client.Error
	if errors.As(err, &ae) && ae.Status == 409 && strings.HasPrefix(ae.Message, "no_servers") {
		// Nothing runs in the environment yet: nothing to sign. A server that joins later reads back as unsigned.
		return nil
	}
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
		if len(out.UpdateAgent) > 0 {
			diags.AddWarning("Some servers cannot hold a signed reboot window",
				fmt.Sprintf("%s run an agent too old to hold a signed reboot window: a reboot there still waits for approver passkeys. Update the agent, then apply again.", strings.Join(out.UpdateAgent, ", ")))
		}
	}
	return r.c.WaitJobs(ctx, ids)
}

func (r *autopilotResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m autopilotModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, &resp.Diagnostics); err != nil {
		fail(&resp.Diagnostics, "Setting the autopilot failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *autopilotResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m autopilotModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, &resp.Diagnostics); err != nil {
		fail(&resp.Diagnostics, "Changing the autopilot failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *autopilotResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m autopilotModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if m.Environment.IsNull() || m.Environment.ValueString() == "" {
		m.Environment = m.ID // after an import
	}
	var out autopilotSettingsAPI
	err := r.c.Get(ctx, client.OpGetAutopilotSettings, r.params(m.Environment.ValueString()), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the autopilot failed", err)
		return
	}
	resp.Diagnostics.Append(r.set(ctx, &m, &out, true)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete puts the defaults back; with sign_reboot_window, the servers' signed window is removed too (held for passkeys).
func (r *autopilotResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m autopilotModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	env := m.Environment.ValueString()
	b := map[string]any{"unattended": false, "scope": autopilotDefaultScope, "soak_s": autopilotDefaultSoak, "wave_size": autopilotDefaultWaveSize, "reboot_window": nil}
	_, err := r.c.Do(ctx, client.OpSetAutopilotSettings, r.params(env), b, nil)
	if client.IsNotFound(err) {
		return // the environment is gone
	}
	if err == nil && m.SignRebootWindow.ValueBool() {
		err = r.sign(ctx, env, true, &resp.Diagnostics)
	}
	if err != nil {
		fail(&resp.Diagnostics, "Putting the autopilot defaults back failed", err)
	}
}

func (r *autopilotResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<environment>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
}
