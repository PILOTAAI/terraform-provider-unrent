package provider

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type databaseHAPlacementDataSource struct{ dsBase }

type databaseHAPlacementModel struct {
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	TopologyID  types.String `tfsdk:"topology_id"`
	Version     types.String `tfsdk:"postgres_version"`
	MemoryMB    types.Int64  `tfsdk:"memory_mb"`
	DiskGB      types.Int64  `tfsdk:"disk_gb"`
	StorageID   types.String `tfsdk:"storage_id"`
	ResultJSON  types.String `tfsdk:"result_json"`
}

func newDatabaseHAPlacementDataSource() datasource.DataSource {
	return &databaseHAPlacementDataSource{}
}

func (d *databaseHAPlacementDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_ha_placement"
}

func (d *databaseHAPlacementDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Read a reviewable regional PostgreSQL placement for an existing planned topology. Requires an organisation admin. Submit the reviewed generation and digest through the Console, CLI, HTTP API or MCP for passkey approval.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"database": schema.StringAttribute{Required: true,
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z][a-z0-9]{0,40}$`), "a Patroni database name")}},
			"topology_id": schema.StringAttribute{Required: true,
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^dbt_[0-9a-f]{20}$`), "a database topology ID")}},
			"postgres_version": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("17", "18")}},
			"memory_mb":        schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(512, 262144)}},
			"disk_gb":          schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(1, 16384)}, MarkdownDescription: "Encrypted expandable data disk (GiB) per member."},
			"storage_id": schema.StringAttribute{Required: true,
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^sto_[0-9a-f]{20}$`), "an offsite storage target ID")}},
			"result_json": schema.StringAttribute{Computed: true, MarkdownDescription: "Plan digest, topology generation, expiry, member placements and archive. Decode with `jsondecode()`."},
		},
	}
}

func (d *databaseHAPlacementDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseHAPlacementModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "dbtopology": m.TopologyID.ValueString()}
	query := url.Values{"version": {m.Version.ValueString()}, "memory_mb": {strconv.FormatInt(m.MemoryMB.ValueInt64(), 10)}, "storage_id": {m.StorageID.ValueString()}}
	if !m.DiskGB.IsNull() && !m.DiskGB.IsUnknown() {
		query.Set("disk_gb", strconv.FormatInt(m.DiskGB.ValueInt64(), 10))
	}
	var out json.RawMessage
	if err := d.c.Get(ctx, client.OpPlanDatabaseHaPlacement, params, query, &out); err != nil {
		fail(&resp.Diagnostics, "Planning database HA placement failed", err)
		return
	}
	m.ResultJSON = types.StringValue(string(out))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
