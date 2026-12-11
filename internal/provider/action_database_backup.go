package provider

// P22 F: actions "unrent_database_backup" and "unrent_database_drill" (action_common.go). CLI: unrent db backup|drill.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// databaseJobAction is a database job started now: a backup or a restore drill.
type databaseJobAction struct {
	actionBase
	suffix, verb, description string
	op                        client.Operation
}

type databaseJobModel struct {
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
}

func newDatabaseBackupAction() action.Action {
	return &databaseJobAction{suffix: "_database_backup", verb: "Backing up", op: client.OpBackupDatabase,
		description: "Backs a database up now (verified in its bucket) and waits for the job (Terraform 1.14 or later). Held for approval where policy requires it; the provider waits for the passkey and never approves. OpenTofu and scripts: `unrent db backup <env>/<database>`."}
}

func newDatabaseDrillAction() action.Action {
	return &databaseJobAction{suffix: "_database_drill", verb: "Drilling a restore of", op: client.OpDrillDatabase,
		description: "Runs a restore drill of a database into scratch now (RPO evidence) and waits for the job (Terraform 1.14 or later); the schedule is `unrent_database.drill_schedule`. Held for approval where policy requires it; the provider waits for the passkey and never approves. OpenTofu and scripts: `unrent db drill <env>/<database>`."}
}

func (a *databaseJobAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + a.suffix
}

func (a *databaseJobAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: a.description,
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"database":    schema.StringAttribute{Required: true, Validators: []validator.String{dbValidator()}},
		},
	}
}

func (a *databaseJobAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var m databaseJobModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	actionInvoke(ctx, a.c, a.op, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}, map[string]any{},
		a.verb+" "+m.Environment.ValueString()+"/"+m.Database.ValueString(), resp)
}
