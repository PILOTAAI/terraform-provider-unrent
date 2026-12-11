package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var postgresFailbackPromotion = regexp.MustCompile(`^job_[0-9A-HJKMNP-TV-Z]{26}$`)
var postgresFailbackState = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)

type postgresFailbackDataSource struct{ dsBase }

type postgresFailbackModel struct {
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	PromotionID types.String `tfsdk:"promotion_id"`
	State       types.String `tfsdk:"state"`
}

func newPostgresFailbackDataSource() datasource.DataSource {
	return &postgresFailbackDataSource{}
}

func (d *postgresFailbackDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_postgres_failback"
}

func (d *postgresFailbackDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read PostgreSQL failback status for an exact forward promotion using an administrator's read-scoped credential. Refresh requires the promotion job ID to match the current failback record. Use the passkey-approved database runbook to prepare a reverse standby or cut over.", Attributes: map[string]schema.Attribute{
		"environment":  schema.StringAttribute{Required: true, MarkdownDescription: "Database environment name.", Validators: []validator.String{envValidator()}},
		"database":     schema.StringAttribute{Required: true, MarkdownDescription: "Database name.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"promotion_id": schema.StringAttribute{Required: true, MarkdownDescription: "Exact forward promotion job ID.", Validators: []validator.String{stringvalidator.RegexMatches(postgresFailbackPromotion, "a promotion job ID")}},
		"state":        schema.StringAttribute{Computed: true, MarkdownDescription: "Current failback phase, such as `available`, `creating`, `fenced` or `rolled_back`."},
	}}
}

func (d *postgresFailbackDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m postgresFailbackModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Promotion string `json:"promotion"`
		State     string `json:"state"`
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}
	if err := d.c.Get(ctx, client.OpGetPostgresFailback, params, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading PostgreSQL failback status failed", err)
		return
	}
	if out.Promotion != m.PromotionID.ValueString() || !postgresFailbackState.MatchString(out.State) {
		resp.Diagnostics.AddError("Invalid PostgreSQL failback status", "The response must identify the requested forward promotion and contain a valid state.")
		return
	}
	m.State = types.StringValue(out.State)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
