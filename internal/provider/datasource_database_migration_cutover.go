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

var migrationCutoverState = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)

type databaseMigrationCutoverDataSource struct{ dsBase }

type databaseMigrationCutoverModel struct {
	Environment       types.String `tfsdk:"environment"`
	Database          types.String `tfsdk:"database"`
	MigrationID       types.String `tfsdk:"migration_id"`
	State             types.String `tfsdk:"state"`
	FinalizationState types.String `tfsdk:"finalization_state"`
}

func newDatabaseMigrationCutoverDataSource() datasource.DataSource {
	return &databaseMigrationCutoverDataSource{}
}

func (d *databaseMigrationCutoverDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_migration_cutover"
}

func (d *databaseMigrationCutoverDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read the phases of a database cutover and its finalization using an administrator's read-scoped credential. Use the migration runbook for requests and passkey approval.", Attributes: map[string]schema.Attribute{
		"environment":        schema.StringAttribute{Required: true, MarkdownDescription: "Source environment name.", Validators: []validator.String{envValidator()}},
		"database":           schema.StringAttribute{Required: true, MarkdownDescription: "Database name in the source environment.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"migration_id":       schema.StringAttribute{Required: true, MarkdownDescription: "Exact migration intent ID.", Validators: []validator.String{stringvalidator.RegexMatches(migrationDraftID, "a migration ID")}},
		"state":              schema.StringAttribute{Computed: true, MarkdownDescription: "Current cutover phase, such as ready, blocked, soak or rolled_back."},
		"finalization_state": schema.StringAttribute{Computed: true, MarkdownDescription: "Current finalization phase, or null before finalization is requested."},
	}}
}

func (d *databaseMigrationCutoverDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseMigrationCutoverModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var out struct {
		Migration    string `json:"migration"`
		State        string `json:"state"`
		Finalization *struct {
			State string `json:"state"`
		} `json:"finalization"`
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "dbmigration": m.MigrationID.ValueString()}
	if err := d.c.Get(ctx, client.OpGetDatabaseMigrationCutover, params, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading database cutover status failed", err)
		return
	}
	if out.Migration != m.MigrationID.ValueString() || !migrationCutoverState.MatchString(out.State) ||
		(out.Finalization != nil && !slices.Contains([]string{"staging", "held", "finalized", "blocked"}, out.Finalization.State)) {
		resp.Diagnostics.AddError("Invalid database cutover status", "The response must identify the requested migration and contain valid states.")
		return
	}
	m.State = types.StringValue(out.State)
	m.FinalizationState = types.StringNull()
	if out.Finalization != nil {
		m.FinalizationState = types.StringValue(out.Finalization.State)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
