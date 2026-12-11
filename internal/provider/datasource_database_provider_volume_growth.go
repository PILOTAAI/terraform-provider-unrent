package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type databaseProviderVolumeGrowthDataSource struct{ dsBase }

type databaseProviderVolumeGrowthModel struct {
	Environment  types.String `tfsdk:"environment"`
	Database     types.String `tfsdk:"database"`
	ChangeID     types.String `tfsdk:"change_id"`
	ProviderKind types.String `tfsdk:"provider_kind"`
	State        types.String `tfsdk:"state"`
}

func newDatabaseProviderVolumeGrowthDataSource() datasource.DataSource {
	return &databaseProviderVolumeGrowthDataSource{}
}

func (d *databaseProviderVolumeGrowthDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_provider_volume_growth"
}

func (d *databaseProviderVolumeGrowthDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read the state of a passkey-reviewed native provider disk growth. Use a read-scoped administrator token or an OIDC token for the exact environment. A postcondition can require applied capacity before a subsequent guest resize.", Attributes: map[string]schema.Attribute{
		"environment":   schema.StringAttribute{Required: true, MarkdownDescription: "Environment name.", Validators: []validator.String{envValidator()}},
		"database":      schema.StringAttribute{Required: true, MarkdownDescription: "Database name.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"change_id":     schema.StringAttribute{Required: true, MarkdownDescription: "UUID of the reviewed growth.", Validators: []validator.String{stringvalidator.RegexMatches(databaseRouteChangeRE, "a growth change id")}},
		"provider_kind": schema.StringAttribute{Required: true, MarkdownDescription: "Cloud provider for the reviewed volume.", Validators: []validator.String{stringvalidator.OneOf("aws", "hetzner", "azure", "gcp")}},
		"state":         schema.StringAttribute{Computed: true, MarkdownDescription: "Current provider growth status. Applied signifies verified provider capacity."},
	}}
}

func (d *databaseProviderVolumeGrowthDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseProviderVolumeGrowthModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	protocol, ok := volumeGrowthProtocols[m.ProviderKind.ValueString()]
	if !ok {
		resp.Diagnostics.AddError("Unsupported database volume provider", "Select aws, hetzner, azure or gcp.")
		return
	}
	var out struct {
		Change string `json:"change"`
		State  string `json:"state"`
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "dbroutechange": m.ChangeID.ValueString()}
	if err := d.c.Get(ctx, protocol.status, params, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading database provider volume growth failed", err)
		return
	}
	if out.Change != m.ChangeID.ValueString() || !knownVolumeGrowthState(out.State) {
		resp.Diagnostics.AddError("Invalid provider growth status", "The response must identify the requested change and contain a known state.")
		return
	}
	m.State = types.StringValue(out.State)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
