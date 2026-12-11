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

var databaseRouteChangeRE = regexp.MustCompile(`^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)

type databaseRouteChangeDataSource struct{ dsBase }

type databaseRouteChangeModel struct {
	Environment  types.String `tfsdk:"environment"`
	Database     types.String `tfsdk:"database"`
	ConnectionID types.String `tfsdk:"connection_id"`
	ChangeID     types.String `tfsdk:"change_id"`
	ProviderKind types.String `tfsdk:"provider_kind"`
	State        types.String `tfsdk:"state"`
}

func newDatabaseRouteChangeDataSource() datasource.DataSource {
	return &databaseRouteChangeDataSource{}
}

func (d *databaseRouteChangeDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_route_change"
}

func (d *databaseRouteChangeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read the state of an exact reviewed database route change. Use an Unrent administrator's read-scoped credential. Requests and passkey approvals happen separately in Unrent. Use `unrent_database_connection_reconciliation` to check whether traffic can use the resulting path.", Attributes: map[string]schema.Attribute{
		"environment":   schema.StringAttribute{Required: true, MarkdownDescription: "Environment name.", Validators: []validator.String{envValidator()}},
		"database":      schema.StringAttribute{Required: true, MarkdownDescription: "Database name in the environment.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"connection_id": schema.StringAttribute{Required: true, MarkdownDescription: "Database connection intent ID.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlConnectionRE, "a connection intent id")}},
		"change_id":     schema.StringAttribute{Required: true, MarkdownDescription: "UUID returned by the request.", Validators: []validator.String{stringvalidator.RegexMatches(databaseRouteChangeRE, "a route change id")}},
		"provider_kind": schema.StringAttribute{Required: true, MarkdownDescription: "`aws`, `gcp`, or `azure`.", Validators: []validator.String{stringvalidator.OneOf("aws", "gcp", "azure")}},
		"state":         schema.StringAttribute{Computed: true, MarkdownDescription: "One of pending_approval, applying, applied, changed, unverified or expired."},
	}}
}

func (d *databaseRouteChangeDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseRouteChangeModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var operation client.Operation
	switch m.ProviderKind.ValueString() {
	case "aws":
		operation = client.OpGetAwsDatabaseRouteChange
	case "gcp":
		operation = client.OpGetGcpDatabasePeeringChange
	case "azure":
		operation = client.OpGetAzureDatabasePeeringChange
	default:
		resp.Diagnostics.AddError("Unsupported database route provider", "Select aws, gcp or azure.")
		return
	}

	var out struct {
		Change string `json:"change"`
		State  string `json:"state"`
	}
	params := client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "dbconnection": m.ConnectionID.ValueString(), "dbroutechange": m.ChangeID.ValueString()}
	if err := d.c.Get(ctx, operation, params, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading database route change failed", err)
		return
	}
	if out.Change != m.ChangeID.ValueString() || !slices.Contains([]string{"pending_approval", "applying", "applied", "changed", "unverified", "expired"}, out.State) {
		resp.Diagnostics.AddError("Invalid database route status", "The response must identify the requested change and contain a known state.")
		return
	}
	m.State = types.StringValue(out.State)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
