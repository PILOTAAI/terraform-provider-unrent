package provider

// P22 C (docs/terraform-v2.md §3.C): unrent_status_maintenance, a scheduled maintenance window on the status page
// (createStatusMaintenance, routes-status.ts). While it runs its components read as under maintenance and automatic
// incidents are held back; subscribers are told when it is scheduled, starts, ends or is cancelled. The platform has no
// editing of a window, so any change of its title, text, components or times replaces it: the old one is cancelled and
// a new one scheduled, and subscribers hear both (the plan says so). Writing the same instant another way (an offset
// instead of Z) changes only the state. Destroy cancels a window that has not ended; one that is over only leaves the
// state. Incidents are events, not configuration: they stay in the console, CLI and API.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The API's rules (apps/control/src/api-v1/routes-status.ts STATUS_PATTERNS, src/status/status-do.ts createMaintenance).
var (
	statusMaintenanceIDRe   = regexpMust(`^mnt_[0-9a-f]{20}$`)
	statusComponentIDRe     = regexpMust(`^cmp_[0-9a-f]{20}$`)
	statusMaintenanceTimeRe = regexpMust(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$`)
)

const (
	statusMaintenanceMaxLength = 7 * 24 * time.Hour
	statusMaintenanceMaxAhead  = 365 * 24 * time.Hour
)

// statusMaintenanceAPI is the StatusMaintenance component.
type statusMaintenanceAPI struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Body       string   `json:"body"`
	Components []string `json:"components"`
	StartsAt   string   `json:"starts_at"`
	EndsAt     string   `json:"ends_at"`
	State      string   `json:"state"`
}

type statusMaintenanceResource struct{ base }

func newStatusMaintenanceResource() resource.Resource { return &statusMaintenanceResource{} }

type statusMaintenanceModel struct {
	ID         types.String `tfsdk:"id"`
	Title      types.String `tfsdk:"title"`
	Body       types.String `tfsdk:"body"`
	Components types.Set    `tfsdk:"components"`
	StartsAt   types.String `tfsdk:"starts_at"`
	EndsAt     types.String `tfsdk:"ends_at"`
	State      types.String `tfsdk:"state"`
}

func (r *statusMaintenanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_maintenance"
}

func (r *statusMaintenanceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	why := "Unrent cannot edit a maintenance window: a change cancels this one and schedules a new one, and subscribers are told of both."
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	times := []validator.String{stringvalidator.RegexMatches(statusMaintenanceTimeRe, "an RFC 3339 time with seconds and a zone, e.g. 2026-12-01T02:00:00Z")}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A scheduled maintenance window on the status page (`unrent_status_page`): while it runs, its components read as under maintenance and automatic incidents are held back; subscribers are told when it is scheduled, starts, ends or is cancelled. " +
			"A window lasts at most 7 days and starts within a year. " + why + " " +
			"Writing the same instant another way (`+01:00` instead of `Z`) changes nothing. " +
			"Destroy cancels a window that has not ended (subscribers are told); a window that is over only leaves the state. A window cancelled in the console before it ended is scheduled again by the next apply. " +
			"Incidents are events, not configuration: post them in the console, CLI or API.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`mnt_…`."},
			"title": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "Shown on the page and in notifications (1–200 characters). " + why,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 200)}},
			"body": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "What happens and what users may notice (1–5000 characters).",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 5000)}},
			"components": schema.SetAttribute{Required: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()}, MarkdownDescription: "The `unrent_status_component` ids under maintenance (1–50).",
				Validators: []validator.Set{setvalidator.SizeBetween(1, 50), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(statusComponentIDRe, "a status component id (cmp_…)"))}},
			"starts_at": schema.StringAttribute{Required: true, Validators: times, MarkdownDescription: "RFC 3339, e.g. `2026-12-01T02:00:00Z`. A different instant replaces the window."},
			"ends_at":   schema.StringAttribute{Required: true, Validators: times, MarkdownDescription: "RFC 3339, after `starts_at`, at most 7 days later. A different instant replaces the window."},
			"state":     schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`scheduled`, `in_progress`, `completed` or `cancelled`."},
		},
	}
}

// statusMaintenanceTime parses a time the schema accepted (unknown or null: ok false).
func statusMaintenanceTime(v types.String) (time.Time, bool) {
	if v.IsNull() || v.IsUnknown() {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, v.ValueString())
	return t, err == nil
}

// statusMaintenanceSameInstant reports whether two times name the same instant (both known and valid).
func statusMaintenanceSameInstant(a, b types.String) bool {
	x, ok1 := statusMaintenanceTime(a)
	y, ok2 := statusMaintenanceTime(b)
	return ok1 && ok2 && x.Equal(y)
}

// ModifyPlan checks a new window against the platform's rules before anything is cancelled, and replaces the window
// when its times name another instant (only the spelling changed: an update that touches only the state).
func (r *statusMaintenanceResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan statusMaintenanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	replacing := req.State.Raw.IsNull()
	if !req.State.Raw.IsNull() {
		var st statusMaintenanceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
		if resp.Diagnostics.HasError() {
			return
		}
		for _, p := range []struct {
			name      string
			plan, old types.String
		}{{"starts_at", plan.StartsAt, st.StartsAt}, {"ends_at", plan.EndsAt, st.EndsAt}} {
			if !p.plan.IsUnknown() && !p.plan.Equal(p.old) && !statusMaintenanceSameInstant(p.plan, p.old) {
				resp.RequiresReplace = append(resp.RequiresReplace, path.Root(p.name))
			}
		}
		replacing = len(resp.RequiresReplace) > 0 || !plan.Title.Equal(st.Title) || !plan.Body.Equal(st.Body) || !plan.Components.Equal(st.Components)
		if replacing && (st.State.ValueString() == "completed" || st.State.ValueString() == "cancelled") {
			resp.Diagnostics.AddError("This maintenance window is over",
				fmt.Sprintf("%s is %s: it cannot be changed or scheduled again. Remove it from the configuration (destroying it only leaves the state), and add a new unrent_status_maintenance for a new window.", st.ID.ValueString(), st.State.ValueString()))
			return
		}
	}
	if !replacing {
		return
	}
	starts, ok1 := statusMaintenanceTime(plan.StartsAt)
	ends, ok2 := statusMaintenanceTime(plan.EndsAt)
	if !ok1 || !ok2 {
		return // unknown until apply: the API checks them
	}
	now := time.Now()
	switch {
	case !ends.After(starts):
		resp.Diagnostics.AddAttributeError(path.Root("ends_at"), "The window ends before it starts", "ends_at must be after starts_at.")
	case !ends.After(now):
		resp.Diagnostics.AddAttributeError(path.Root("ends_at"), "The window has already ended", "Unrent schedules only windows that have not ended. Remove this window from the configuration, or give it future times.")
	case ends.Sub(starts) > statusMaintenanceMaxLength:
		resp.Diagnostics.AddAttributeError(path.Root("ends_at"), "The window is too long", "A maintenance window lasts at most 7 days.")
	case starts.Sub(now) > statusMaintenanceMaxAhead:
		resp.Diagnostics.AddAttributeError(path.Root("starts_at"), "The window starts too far ahead", "A maintenance window starts within a year.")
	}
}

func (r *statusMaintenanceResource) get(ctx context.Context, id string) (*statusMaintenanceAPI, error) {
	var v statusMaintenanceAPI
	if err := r.c.Get(ctx, client.OpGetStatusMaintenance, client.Params{"maintenance": id}, nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// set copies the API's window into the model; a time the configuration spells differently but names the same instant
// keeps the configuration's spelling.
func (r *statusMaintenanceResource) set(ctx context.Context, m *statusMaintenanceModel, v *statusMaintenanceAPI) {
	m.ID = types.StringValue(v.ID)
	m.Title = types.StringValue(v.Title)
	m.Body = types.StringValue(v.Body)
	m.Components, _ = types.SetValueFrom(ctx, types.StringType, append([]string{}, v.Components...))
	if !statusMaintenanceSameInstant(m.StartsAt, types.StringValue(v.StartsAt)) {
		m.StartsAt = types.StringValue(v.StartsAt)
	}
	if !statusMaintenanceSameInstant(m.EndsAt, types.StringValue(v.EndsAt)) {
		m.EndsAt = types.StringValue(v.EndsAt)
	}
	m.State = types.StringValue(v.State)
}

func (r *statusMaintenanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m statusMaintenanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	comps := []string{}
	resp.Diagnostics.Append(m.Components.ElementsAs(ctx, &comps, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"title": m.Title.ValueString(), "body": m.Body.ValueString(), "components": comps, "starts_at": m.StartsAt.ValueString(), "ends_at": m.EndsAt.ValueString()}
	var v statusMaintenanceAPI
	if _, err := r.c.Do(ctx, client.OpCreateStatusMaintenance, nil, body, &v); err != nil {
		fail(&resp.Diagnostics, "Scheduling the maintenance window failed", err)
		return
	}
	r.set(ctx, &m, &v)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *statusMaintenanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m statusMaintenanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	v, err := r.get(ctx, m.ID.ValueString())
	ends, known := statusMaintenanceTime(m.EndsAt)
	over := known && !ends.After(time.Now())
	if client.IsNotFound(err) {
		if over && !m.State.IsNull() {
			// The page keeps a window's record for its history, then prunes it: a window that is over stays as it was.
			if m.State.ValueString() != "cancelled" {
				m.State = types.StringValue("completed")
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the maintenance window failed", err)
		return
	}
	// Cancelled in the console before it ended: gone, so the next apply schedules it again.
	if v.State == "cancelled" && !over {
		resp.State.RemoveResource(ctx)
		return
	}
	r.set(ctx, &m, v)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update stores the configuration's spelling of the same times (any other change replaces the window).
func (r *statusMaintenanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st statusMaintenanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.ID, m.State = st.ID, st.State
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// statusMaintenanceIsOver reports the API's 409 for a window that is over or already cancelled.
func statusMaintenanceIsOver(err error) bool {
	var e *client.Error
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

// Delete cancels the window unless it is over (or already cancelled): nothing is left to cancel then.
func (r *statusMaintenanceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m statusMaintenanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpCancelStatusMaintenance, client.Params{"maintenance": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) && !statusMaintenanceIsOver(err) {
		fail(&resp.Diagnostics, "Cancelling the maintenance window failed", err)
	}
}

func (r *statusMaintenanceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !statusMaintenanceIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("expected a maintenance window id (mnt_…), got %q", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
