package provider

// Security Scanning v2 M4: a scheduled re-rehearsal of the release that is live for one service. The schedule never
// names an image; each run resolves the admitted live release when it is dispatched and waits for its own passkey
// approval. Configuration changes replace the schedule (the API has no in-place update); `paused` pauses or resumes it.

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type rehearsalScheduleResource struct{ base }
type rehearsalScheduleModel struct {
	ID                  types.String `tfsdk:"id"`
	Environment         types.String `tfsdk:"environment"`
	Service             types.String `tfsdk:"service"`
	TargetAgent         types.String `tfsdk:"target_agent"`
	Platform            types.String `tfsdk:"platform"`
	Every               types.String `tfsdk:"every"`
	HourUTC             types.Int64  `tfsdk:"hour_utc"`
	WeekdayUTC          types.Int64  `tfsdk:"weekday_utc"`
	RetryMaxAttempts    types.Int64  `tfsdk:"retry_max_attempts"`
	RetryBackoffMinutes types.Int64  `tfsdk:"retry_backoff_minutes"`
	Paused              types.Bool   `tfsdk:"paused"`
	State               types.String `tfsdk:"state"`
	PauseReason         types.String `tfsdk:"pause_reason"`
	PolicyRevision      types.Int64  `tfsdk:"policy_revision"`
	NextSlotAt          types.String `tfsdk:"next_slot_at"`
}

type rehearsalScheduleConfig struct {
	Type        string `json:"type"`
	Environment string `json:"environment"`
	Service     string `json:"service"`
	TargetAgent string `json:"target_agent"`
	Platform    string `json:"platform"`
	Cadence     struct {
		Every      string `json:"every"`
		HourUTC    int64  `json:"hour_utc"`
		WeekdayUTC *int64 `json:"weekday_utc,omitempty"`
	} `json:"cadence"`
	Retry struct {
		MaxAttempts    int64 `json:"max_attempts"`
		BackoffMinutes int64 `json:"backoff_minutes"`
	} `json:"retry"`
}
type rehearsalSchedule struct {
	ID             string                  `json:"id"`
	State          string                  `json:"state"`
	PauseReason    *string                 `json:"pause_reason"`
	Config         rehearsalScheduleConfig `json:"config"`
	PolicyRevision int64                   `json:"policy_revision"`
	NextSlotAt     *string                 `json:"next_slot_at"`
}
type rehearsalScheduleEnvelope struct {
	Schedule rehearsalSchedule `json:"schedule"`
}

var rehearsalScheduleIDRe = regexpMust(`^rsc_[0-9a-f]{20}$`)

func newRehearsalScheduleResource() resource.Resource { return &rehearsalScheduleResource{} }
func (r *rehearsalScheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_release_rehearsal_schedule"
}
func (r *rehearsalScheduleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	replaceInt := []planmodifier.Int64{int64planmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{MarkdownDescription: "Re-rehearse the release that is live for one service on a fixed daily or weekly UTC slot, so rehearsal evidence is refreshed before it expires. The schedule never chooses an image: each run resolves the admitted live release when it is dispatched, and each run still waits for its own passkey approval. It is bound to the release policy revision it was created or resumed under; a policy change pauses it (`pause_reason = \"policy_revision_changed\"`) until `paused` is set back to false. Changing the schedule's configuration replaces it. Destroy deletes the schedule and keeps its history. Paid plans; needs the `deploy` scope and the admin role.", Attributes: map[string]schema.Attribute{
		"id":                    schema.StringAttribute{Computed: true, PlanModifiers: keep},
		"environment":           schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
		"service":               schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[a-z][a-z0-9-]{0,62}$`), "a service name")}},
		"target_agent":          schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(releaseRehearsalAgentRe, "a server id (agt_…)")}, MarkdownDescription: "The trusted isolated nonproduction server the rehearsals run on."},
		"platform":              schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("linux/amd64", "linux/arm64")}},
		"every":                 schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("day", "week")}},
		"hour_utc":              schema.Int64Attribute{Required: true, PlanModifiers: replaceInt, Validators: []validator.Int64{int64validator.Between(0, 23)}},
		"weekday_utc":           schema.Int64Attribute{Optional: true, PlanModifiers: replaceInt, Validators: []validator.Int64{int64validator.Between(0, 6)}, MarkdownDescription: "Required when `every = \"week\"`, and not allowed otherwise. 0 is Sunday."},
		"retry_max_attempts":    schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(2), PlanModifiers: replaceInt, Validators: []validator.Int64{int64validator.Between(1, 3)}, MarkdownDescription: "Dispatch attempts per slot, including the first. Default 2."},
		"retry_backoff_minutes": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(60), PlanModifiers: replaceInt, Validators: []validator.Int64{int64validator.Between(15, 240)}, MarkdownDescription: "Minutes between attempts in one slot. Default 60."},
		"paused":                schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "Pause or resume the schedule. Resuming rebinds it to the current release policy revision; paused time is never caught up."},
		"state":                 schema.StringAttribute{Computed: true, MarkdownDescription: "`active` or `paused`."},
		"pause_reason":          schema.StringAttribute{Computed: true, MarkdownDescription: "Why the schedule is paused: `owner`, `policy_revision_changed` or `plan_unavailable`."},
		"policy_revision":       schema.Int64Attribute{Computed: true},
		"next_slot_at":          schema.StringAttribute{Computed: true},
	}}
}

func (r *rehearsalScheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m rehearsalScheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Every.IsUnknown() || m.WeekdayUTC.IsUnknown() {
		return
	}
	if m.Every.ValueString() == "week" && m.WeekdayUTC.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("weekday_utc"), "Missing weekday", "A weekly schedule needs weekday_utc (0 is Sunday).")
	}
	if m.Every.ValueString() == "day" && !m.WeekdayUTC.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("weekday_utc"), "Unexpected weekday", "weekday_utc applies only when every = \"week\".")
	}
}

func (r *rehearsalScheduleResource) params(m *rehearsalScheduleModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "schedule": m.ID.ValueString()}
}

// set copies the API's view into the model, after checking it is the schedule the model names.
func (r *rehearsalScheduleResource) set(m *rehearsalScheduleModel, s rehearsalSchedule) error {
	if !rehearsalScheduleIDRe.MatchString(s.ID) || (!m.ID.IsNull() && !m.ID.IsUnknown() && m.ID.ValueString() != s.ID) || s.Config.Environment != m.Environment.ValueString() {
		return fmt.Errorf("the API returned schedule %q in environment %q", s.ID, s.Config.Environment)
	}
	cfg := s.Config
	m.ID, m.Service, m.TargetAgent, m.Platform = types.StringValue(s.ID), types.StringValue(cfg.Service), types.StringValue(cfg.TargetAgent), types.StringValue(cfg.Platform)
	m.Every, m.HourUTC = types.StringValue(cfg.Cadence.Every), types.Int64Value(cfg.Cadence.HourUTC)
	m.WeekdayUTC = types.Int64Null()
	if cfg.Cadence.WeekdayUTC != nil {
		m.WeekdayUTC = types.Int64Value(*cfg.Cadence.WeekdayUTC)
	}
	m.RetryMaxAttempts, m.RetryBackoffMinutes = types.Int64Value(cfg.Retry.MaxAttempts), types.Int64Value(cfg.Retry.BackoffMinutes)
	m.State, m.Paused, m.PolicyRevision = types.StringValue(s.State), types.BoolValue(s.State == "paused"), types.Int64Value(s.PolicyRevision)
	m.PauseReason, m.NextSlotAt = types.StringPointerValue(s.PauseReason), types.StringPointerValue(s.NextSlotAt)
	return nil
}

func (r *rehearsalScheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m rehearsalScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg := rehearsalScheduleConfig{Type: "unrent.release-rehearsal-schedule/v1", Environment: m.Environment.ValueString(), Service: m.Service.ValueString(), TargetAgent: m.TargetAgent.ValueString(), Platform: m.Platform.ValueString()}
	cfg.Cadence.Every, cfg.Cadence.HourUTC = m.Every.ValueString(), m.HourUTC.ValueInt64()
	if !m.WeekdayUTC.IsNull() {
		w := m.WeekdayUTC.ValueInt64()
		cfg.Cadence.WeekdayUTC = &w
	}
	cfg.Retry.MaxAttempts, cfg.Retry.BackoffMinutes = m.RetryMaxAttempts.ValueInt64(), m.RetryBackoffMinutes.ValueInt64()
	var out rehearsalScheduleEnvelope
	if _, err := r.c.Do(ctx, client.OpCreateRehearsalSchedule, client.Params{"env": cfg.Environment}, cfg, &out); err != nil {
		fail(&resp.Diagnostics, "Creating the rehearsal schedule failed", err)
		return
	}
	wantPaused := m.Paused.ValueBool()
	m.ID = types.StringUnknown()
	if err := r.set(&m, out.Schedule); err != nil {
		resp.Diagnostics.AddError("Invalid rehearsal schedule response", err.Error())
		return
	}
	// Save the schedule before any pause, so a failed pause leaves it tracked rather than orphaned.
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if wantPaused && !resp.Diagnostics.HasError() {
		r.toggle(ctx, &m, true, &resp.Diagnostics)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *rehearsalScheduleResource) toggle(ctx context.Context, m *rehearsalScheduleModel, pause bool, diags interface {
	AddError(string, string)
	HasError() bool
}) {
	op, what := client.OpResumeRehearsalSchedule, "Resuming"
	if pause {
		op, what = client.OpPauseRehearsalSchedule, "Pausing"
	}
	var out rehearsalScheduleEnvelope
	if _, err := r.c.Do(ctx, op, r.params(m), map[string]any{}, &out); err != nil {
		diags.AddError(what+" the rehearsal schedule failed", err.Error())
		return
	}
	if err := r.set(m, out.Schedule); err != nil {
		diags.AddError("Invalid rehearsal schedule response", err.Error())
	}
}

func (r *rehearsalScheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m rehearsalScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !rehearsalScheduleIDRe.MatchString(m.ID.ValueString()) {
		resp.Diagnostics.AddError("Invalid rehearsal schedule state", "The stored schedule id is malformed.")
		return
	}
	var out rehearsalScheduleEnvelope
	err := r.c.Get(ctx, client.OpGetRehearsalSchedule, r.params(&m), nil, &out)
	if client.IsNotFound(err) || (err == nil && out.Schedule.State == "deleted") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the rehearsal schedule failed", err)
		return
	}
	if err := r.set(&m, out.Schedule); err != nil {
		resp.Diagnostics.AddError("Invalid rehearsal schedule response", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update only pauses or resumes: every configuration attribute requires replacement.
func (r *rehearsalScheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state rehearsalScheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Paused.ValueBool() != (state.State.ValueString() == "paused") {
		r.toggle(ctx, &state, plan.Paused.ValueBool(), &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *rehearsalScheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m rehearsalScheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteRehearsalSchedule, r.params(&m), nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Deleting the rehearsal schedule failed", err)
	}
}

func (r *rehearsalScheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<rsc_…>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[1])...)
}
