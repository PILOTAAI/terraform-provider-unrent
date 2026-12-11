package provider

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var migrationReviewID = regexp.MustCompile(`^chr_[a-f0-9]{20}$`)
var migrationReviewKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{7,79}$`)
var migrationReviewActions = []string{"dispatch", "pause", "cancel"}
var migrationReviewStates = []string{"pending", "confirming", "confirmed", "failed", "dismissed", "expired"}

type environmentMigrationReview struct{ base }

type environmentMigrationReviewModel struct {
	ID             types.String `tfsdk:"id"`
	Environment    types.String `tfsdk:"environment"`
	MigrationID    types.String `tfsdk:"migration_id"`
	Action         types.String `tfsdk:"action"`
	Revision       types.Int64  `tfsdk:"revision"`
	IdempotencyKey types.String `tfsdk:"idempotency_key"`
	State          types.String `tfsdk:"state"`
	ConfirmURL     types.String `tfsdk:"confirm_url"`
	ExpiresAt      types.String `tfsdk:"expires_at"`
}

type migrationReviewResponse struct {
	ID             string `json:"id"`
	Environment    string `json:"environment"`
	MigrationID    string `json:"migration_id"`
	Action         string `json:"action"`
	Revision       int64  `json:"revision"`
	IdempotencyKey string `json:"idempotency_key"`
	State          string `json:"state"`
	ConfirmURL     string `json:"confirm_url"`
	ExpiresAt      string `json:"expires_at"`
}

func newEnvironmentMigrationReview() resource.Resource { return &environmentMigrationReview{} }

func (r *environmentMigrationReview) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment_migration_review"
}

func (r *environmentMigrationReview) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Submit an exact migration revision for human passkey review. A pending review does not execute a migration effect. Destroy withdraws the pending review. Keep using the credential that submitted the review to read or withdraw it.",
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "Review request ID."},
			"environment":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}, MarkdownDescription: "Unrent environment."},
			"migration_id":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(environmentMigrationID, "an environment migration ID")}, MarkdownDescription: "Exact recorded migration ID."},
			"action":          schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf(migrationReviewActions...)}, MarkdownDescription: "Operation to review: dispatch, pause or cancel."},
			"revision":        schema.Int64Attribute{Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, Validators: []validator.Int64{int64validator.Between(1, 9007199254740991)}, MarkdownDescription: "Workflow revision shown to the reviewer."},
			"idempotency_key": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.RegexMatches(migrationReviewKey, "an idempotency key")}, MarkdownDescription: "Stable, non-secret key for this request. Use a fresh key for a new review."},
			"state":           schema.StringAttribute{Computed: true, MarkdownDescription: "Recorded review state."},
			"confirm_url":     schema.StringAttribute{Computed: true, MarkdownDescription: "Console page for passkey confirmation."},
			"expires_at":      schema.StringAttribute{Computed: true, MarkdownDescription: "Review expiry in RFC 3339."},
		},
	}
}

func (m environmentMigrationReviewModel) params() client.Params {
	p := client.Params{"env": m.Environment.ValueString(), "migration": m.MigrationID.ValueString()}
	if !m.ID.IsNull() && !m.ID.IsUnknown() {
		p["migrationreview"] = m.ID.ValueString()
	}
	return p
}

func (m *environmentMigrationReviewModel) readResponse(out migrationReviewResponse) error {
	_, dateErr := time.Parse(time.RFC3339, out.ExpiresAt)
	if !migrationReviewID.MatchString(out.ID) || out.Environment != m.Environment.ValueString() || out.MigrationID != m.MigrationID.ValueString() ||
		(!m.ID.IsNull() && !m.ID.IsUnknown() && out.ID != m.ID.ValueString()) ||
		(!m.Action.IsNull() && out.Action != m.Action.ValueString()) ||
		(!m.Revision.IsNull() && out.Revision != m.Revision.ValueInt64()) ||
		(!m.IdempotencyKey.IsNull() && out.IdempotencyKey != m.IdempotencyKey.ValueString()) ||
		!slices.Contains(migrationReviewActions, out.Action) || !slices.Contains(migrationReviewStates, out.State) ||
		out.Revision < 1 || out.Revision > 9007199254740991 || !migrationReviewKey.MatchString(out.IdempotencyKey) ||
		out.ConfirmURL == "" || dateErr != nil {
		return errors.New("the API did not return the requested migration review")
	}
	m.ID = types.StringValue(out.ID)
	m.Action = types.StringValue(out.Action)
	m.Revision = types.Int64Value(out.Revision)
	m.IdempotencyKey = types.StringValue(out.IdempotencyKey)
	m.State = types.StringValue(out.State)
	m.ConfirmURL = types.StringValue(out.ConfirmURL)
	m.ExpiresAt = types.StringValue(out.ExpiresAt)
	return nil
}

func (r *environmentMigrationReview) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m environmentMigrationReviewModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"action": m.Action.ValueString(), "revision": m.Revision.ValueInt64(), "idempotency_key": m.IdempotencyKey.ValueString()}
	var out migrationReviewResponse
	if _, err := r.c.Do(ctx, client.OpRequestEnvironmentMigrationReview, m.params(), body, &out); err != nil {
		fail(&resp.Diagnostics, "Submitting the migration review failed", err)
		return
	}
	if err := m.readResponse(out); err != nil {
		fail(&resp.Diagnostics, "Invalid migration review", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *environmentMigrationReview) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m environmentMigrationReviewModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out migrationReviewResponse
	if err := r.c.Get(ctx, client.OpGetEnvironmentMigrationReview, m.params(), nil, &out); client.IsNotFound(err) {
		// The review, its migration or its environment is gone: forget it, so plan and destroy keep working.
		resp.Diagnostics.AddWarning("Migration review no longer exists", "Unrent has no migration review "+m.ID.ValueString()+"; it was removed from state.")
		resp.State.RemoveResource(ctx)
		return
	} else if err != nil {
		fail(&resp.Diagnostics, "Reading the migration review failed", err)
		return
	}
	if err := m.readResponse(out); err != nil {
		fail(&resp.Diagnostics, "Invalid migration review", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *environmentMigrationReview) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Migration reviews are immutable", "Submit a new request with a fresh idempotency key for a different operation.")
}

func (r *environmentMigrationReview) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m environmentMigrationReviewModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out migrationReviewResponse
	if _, err := r.c.Do(ctx, client.OpWithdrawEnvironmentMigrationReview, m.params(), nil, &out); client.IsNotFound(err) {
		return // already gone: nothing left to withdraw
	} else if err != nil {
		fail(&resp.Diagnostics, "Withdrawing the migration review failed", err)
		return
	}
	if err := m.readResponse(out); err != nil {
		fail(&resp.Diagnostics, "Invalid migration review", err)
		return
	}
	if out.State == "pending" || out.State == "confirming" {
		resp.Diagnostics.AddError("Migration review still active", "Check the current review before removing it from state.")
	}
}

func (r *environmentMigrationReview) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	env, rest, found := strings.Cut(req.ID, "/")
	migration, id, tail := strings.Cut(rest, "/")
	if !found || !tail || env == "" || !environmentMigrationID.MatchString(migration) || !migrationReviewID.MatchString(id) {
		resp.Diagnostics.AddError("Invalid migration review import ID", "Use <environment>/<migration_id>/<review_id>.")
		return
	}
	for name, value := range map[string]string{"environment": env, "migration_id": migration, "id": id} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), value)...)
	}
}
