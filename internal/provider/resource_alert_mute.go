package provider

// P22 C (docs/terraform-v2.md §3.C): unrent_alert_mute, a mute of one alert rule (the rules are fixed by design), on one
// server or on every server, until a fixed time (5 minutes to 7 days ahead when it is set). An absolute end, not a
// duration: a mute that ended stays in the state as ended (active = false) instead of being muted again on every apply.
// Changing the end, the rule or the server changes the same mute in place (PATCH), so there is no moment in between
// when the alert would notify; a mute that has already ended cannot be changed and is replaced. Removed elsewhere
// before its end, it is planned again. No job, no approval: muting is the developer's, as in the console.

import (
	"context"
	"time"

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

var (
	alertMuteIDRe   = regexpMust(`^mut_[0-9a-f]{20}$`)
	alertMuteRuleRe = regexpMust(`^[a-z][a-z0-9_]{1,63}$`)
)

// alertMuteNow is the clock the plan checks and the "ended" test read (a test moves it forward).
var alertMuteNow = time.Now

const (
	alertMuteMin = 5 * time.Minute
	alertMuteMax = 7 * 24 * time.Hour
)

// alertMuteAPI is the AlertMute component.
type alertMuteAPI struct {
	ID      string  `json:"id"`
	Rule    string  `json:"rule"`
	AgentID *string `json:"agent_id"`
	Until   int64   `json:"until"`
}

type alertMuteOut struct {
	Mute alertMuteAPI `json:"mute"`
}

type alertMuteResource struct{ base }

func newAlertMuteResource() resource.Resource { return &alertMuteResource{} }

type alertMuteModel struct {
	ID       types.String `tfsdk:"id"`
	Rule     types.String `tfsdk:"rule"`
	ServerID types.String `tfsdk:"server_id"`
	Until    types.String `tfsdk:"until"`
	Active   types.Bool   `tfsdk:"active"`
}

func (r *alertMuteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_mute"
}

func (r *alertMuteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Mutes one alert rule on one server or on every server until a fixed time. Muted alerts are still recorded and shown, not notified; when the mute ends, an alert still firing is notified. The alert rules themselves are fixed by design (docs/alerts.md §2). Changing `until`, `rule` or `server_id` changes the same mute in place; a mute that has ended stays in the state with `active = false` (it is not muted again) and a later `until` replaces it. Needs a developer.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`mut_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"rule": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The alert rule, e.g. `disk_usage`, `backup_late`, `service_down` (docs/alerts.md §2; the API refuses any other).",
				Validators:          []validator.String{stringvalidator.RegexMatches(alertMuteRuleRe, "an alert rule id such as disk_usage")},
			},
			"server_id": schema.StringAttribute{Optional: true, MarkdownDescription: "The server (`agt_…`); unset: every server.", Validators: []validator.String{agentValidator()}},
			"until": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "When the mute ends (RFC 3339, e.g. `2026-12-01T08:00:00Z`): 5 minutes to 7 days after the apply that sets it.",
				Validators:          []validator.String{alertMuteTimeValidator{}},
			},
			"active": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the mute is still in force (false once `until` has passed)."},
		},
	}
}

// alertMuteTimeValidator: until is an RFC 3339 time.
type alertMuteTimeValidator struct{}

func (alertMuteTimeValidator) Description(context.Context) string { return "an RFC 3339 time" }
func (v alertMuteTimeValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (alertMuteTimeValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	if _, err := time.Parse(time.RFC3339, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid time", "until must be an RFC 3339 time such as 2026-12-01T08:00:00Z: "+err.Error())
	}
}

func alertMuteMillis(s string) (int64, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

// ModifyPlan checks a new end at plan time, and replaces a mute that has ended (it cannot be changed any more).
func (r *alertMuteResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan alertMuteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !known(plan.Until) || !known(plan.Rule) || plan.ServerID.IsUnknown() {
		return
	}
	var state *alertMuteModel
	if !req.State.Raw.IsNull() {
		state = &alertMuteModel{}
		resp.Diagnostics.Append(req.State.Get(ctx, state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if plan.Until.Equal(state.Until) && plan.Rule.Equal(state.Rule) && plan.ServerID.Equal(state.ServerID) {
			return // nothing changes (an ended mute stays ended)
		}
	}
	ms, ok := alertMuteMillis(plan.Until.ValueString())
	if !ok {
		return
	}
	left := time.UnixMilli(ms).Sub(alertMuteNow())
	if left < alertMuteMin || left > alertMuteMax {
		resp.Diagnostics.AddAttributeError(path.Root("until"), "Mute end out of range", "until must be 5 minutes to 7 days from now (it is "+left.Round(time.Minute).String()+" away). A mute that should end now: remove the resource.")
		return
	}
	if state != nil && known(state.Active) && !state.Active.ValueBool() {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("until"))
	}
}

func (r *alertMuteResource) set(m *alertMuteModel, a *alertMuteAPI) {
	m.ID = types.StringValue(a.ID)
	m.Rule = types.StringValue(a.Rule)
	m.ServerID = nullStr(a.AgentID)
	// Keep the configuration's spelling of the same instant (a time zone offset, fewer digits).
	if ms, ok := alertMuteMillis(str(m.Until)); !ok || ms != a.Until {
		m.Until = types.StringValue(time.UnixMilli(a.Until).UTC().Format(time.RFC3339Nano))
	}
	m.Active = types.BoolValue(true)
}

func (r *alertMuteResource) body(m *alertMuteModel, create bool) map[string]any {
	ms, _ := alertMuteMillis(m.Until.ValueString())
	b := map[string]any{"rule": m.Rule.ValueString(), "until": ms}
	if known(m.ServerID) {
		b["agent_id"] = m.ServerID.ValueString()
	} else if !create {
		b["agent_id"] = nil // every server again
	}
	return b
}

func (r *alertMuteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m alertMuteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out alertMuteOut
	if _, err := r.c.Do(ctx, client.OpCreateAlertMute, nil, r.body(&m, true), &out); err != nil {
		fail(&resp.Diagnostics, "Muting the alert rule failed", err)
		return
	}
	r.set(&m, &out.Mute)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *alertMuteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m alertMuteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out alertMuteOut
	err := r.c.Get(ctx, client.OpGetAlertMute, client.Params{"mute": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		// Ended as configured: it stays, ended. Removed before its end (or never imported): planned again.
		if ms, ok := alertMuteMillis(str(m.Until)); ok && alertMuteNow().UnixMilli() >= ms {
			m.Active = types.BoolValue(false)
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the alert mute failed", err)
		return
	}
	r.set(&m, &out.Mute)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *alertMuteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m alertMuteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out alertMuteOut
	if _, err := r.c.Do(ctx, client.OpUpdateAlertMute, client.Params{"mute": m.ID.ValueString()}, r.body(&m, false), &out); err != nil {
		fail(&resp.Diagnostics, "Changing the alert mute failed", err)
		return
	}
	r.set(&m, &out.Mute)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *alertMuteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m alertMuteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteAlertMute, client.Params{"mute": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Ending the alert mute failed", err)
	}
}

func (r *alertMuteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !alertMuteIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected mut_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
