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

type databaseVolumeDataSource struct{ dsBase }
type databaseVolumeModel struct {
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	Encrypted   types.Bool   `tfsdk:"encrypted"`
	DiskGB      types.Int64  `tfsdk:"disk_gb"`
	ReportedAt  types.Int64  `tfsdk:"reported_at"`
}

func newDatabaseVolumeDataSource() datasource.DataSource { return &databaseVolumeDataSource{} }

func (d *databaseVolumeDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_volume"
}

func (d *databaseVolumeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read the database server's encrypted-volume report. Schedule growth separately as passkey-approved maintenance.", Attributes: map[string]schema.Attribute{
		"environment": schema.StringAttribute{Required: true, MarkdownDescription: "Environment name.", Validators: []validator.String{envValidator()}},
		"database":    schema.StringAttribute{Required: true, MarkdownDescription: "Database name.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"encrypted":   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the server reports an encrypted volume. Null while no report is available."},
		"disk_gb":     schema.Int64Attribute{Computed: true, MarkdownDescription: "Reported encrypted capacity in GiB. Null for a plain volume or an unknown capacity."},
		"reported_at": schema.Int64Attribute{Computed: true, MarkdownDescription: "Time of the last report, in milliseconds since the epoch."},
	}}
}

func (d *databaseVolumeDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseVolumeModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Encrypted  *bool  `json:"encrypted"`
		DiskGB     *int64 `json:"disk_gb"`
		ReportedAt *int64 `json:"reported_at"`
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}
	if err := d.c.Get(ctx, client.OpGetDatabaseVolume, params, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading database volume failed", err)
		return
	}
	m.Encrypted = types.BoolPointerValue(out.Encrypted)
	m.DiskGB = types.Int64PointerValue(out.DiskGB)
	m.ReportedAt = types.Int64PointerValue(out.ReportedAt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
