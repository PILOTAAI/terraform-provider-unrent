package provider

import (
	"context"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var environmentMigrationID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)
var environmentMigrationStatuses = []string{
	"awaiting_cutover", "fencing", "fenced", "ready_to_commit", "committing", "soaking", "complete",
	"cancelled", "rolling_back", "rolled_back", "retirement_ready", "source_released", "needs_attention", "paused",
}

type environmentMigrationDataSource struct{ dsBase }

type environmentMigrationModel struct {
	Environment                types.String `tfsdk:"environment"`
	MigrationID                types.String `tfsdk:"migration_id"`
	Status                     types.String `tfsdk:"status"`
	Revision                   types.Int64  `tfsdk:"revision"`
	SourceHeld                 types.Bool   `tfsdk:"source_held"`
	ReconciliationRequired     types.Bool   `tfsdk:"reconciliation_required"`
	FirstTargetAttemptRecorded types.Bool   `tfsdk:"first_target_attempt_recorded"`
}

func newEnvironmentMigrationDataSource() datasource.DataSource {
	return &environmentMigrationDataSource{}
}

func (d *environmentMigrationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment_migration"
}

func (d *environmentMigrationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Read an existing server migration workflow. Refresh reports status and holds without advancing the migration. Use the scoped HTTP API or CLI for explicit passkey-approved operations.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}, MarkdownDescription: "Unrent environment."},
			"migration_id": schema.StringAttribute{Required: true,
				Validators: []validator.String{stringvalidator.RegexMatches(environmentMigrationID, "an environment migration ID")}, MarkdownDescription: "Exact migration ID."},
			"status":                        schema.StringAttribute{Computed: true, MarkdownDescription: "Current workflow status."},
			"revision":                      schema.Int64Attribute{Computed: true, MarkdownDescription: "Current workflow revision."},
			"source_held":                   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the source hold is still active."},
			"reconciliation_required":       schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether signed reconciliation is required."},
			"first_target_attempt_recorded": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the first target attempt has been recorded."},
		},
	}
}

func (d *environmentMigrationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m environmentMigrationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Workflow struct {
			ID                         string `json:"migration_id"`
			Status                     string `json:"status"`
			Revision                   int64  `json:"revision"`
			SourceHeld                 *bool  `json:"source_held"`
			ReconciliationRequired     *bool  `json:"reconciliation_required"`
			FirstTargetAttemptRecorded *bool  `json:"first_target_attempt_recorded"`
		} `json:"workflow"`
	}
	params := client.Params{"env": m.Environment.ValueString(), "migration": m.MigrationID.ValueString()}
	if err := d.c.Get(ctx, client.OpGetEnvironmentMigrationWorkflow, params, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading environment migration failed", err)
		return
	}
	w := out.Workflow
	if w.ID != m.MigrationID.ValueString() || !slices.Contains(environmentMigrationStatuses, w.Status) || w.Revision < 1 ||
		w.SourceHeld == nil || w.ReconciliationRequired == nil || w.FirstTargetAttemptRecorded == nil {
		resp.Diagnostics.AddError("Invalid environment migration status", "The response must identify the requested workflow and include its current revision and hold state.")
		return
	}
	m.Status = types.StringValue(w.Status)
	m.Revision = types.Int64Value(w.Revision)
	m.SourceHeld = types.BoolValue(*w.SourceHeld)
	m.ReconciliationRequired = types.BoolValue(*w.ReconciliationRequired)
	m.FirstTargetAttemptRecorded = types.BoolValue(*w.FirstTargetAttemptRecorded)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
