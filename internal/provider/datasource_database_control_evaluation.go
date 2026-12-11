package provider

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var databaseControlDatabaseRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
var databaseControlConnectionRE = regexp.MustCompile(`^cni_[0-9a-f]{20}$`)

type databaseResidencyEvaluationDataSource struct{ dsBase }
type databaseResidencyEvaluationModel struct {
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	ResultJSON  types.String `tfsdk:"result_json"`
}

type databaseReplicaDataSource struct{ dsBase }

type databaseReplicaModel struct {
	Environment types.String `tfsdk:"environment"`
	Database    types.String `tfsdk:"database"`
	ResultJSON  types.String `tfsdk:"result_json"`
}

func newDatabaseReplicaDataSource() datasource.DataSource { return &databaseReplicaDataSource{} }

func (d *databaseReplicaDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_replica"
}

func (d *databaseReplicaDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Read the enrolled database writer, standby and outstanding jobs.", Attributes: map[string]schema.Attribute{
		"environment": schema.StringAttribute{Required: true, MarkdownDescription: "The database's environment.", Validators: []validator.String{envValidator()}},
		"database":    schema.StringAttribute{Required: true, MarkdownDescription: "The database's name inside the environment.", Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"result_json": schema.StringAttribute{Computed: true, MarkdownDescription: "Writer and replica status without credentials. Decode with `jsondecode()`."},
	}}
}

func (d *databaseReplicaDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseReplicaModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out json.RawMessage
	if err := d.c.Get(ctx, client.OpGetDatabaseReplica, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading the database replica failed", err)
		return
	}
	m.ResultJSON = types.StringValue(string(out))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func newDatabaseResidencyEvaluationDataSource() datasource.DataSource {
	return &databaseResidencyEvaluationDataSource{}
}
func (d *databaseResidencyEvaluationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_residency_evaluation"
}
func (d *databaseResidencyEvaluationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Fail-closed, environment-scoped residency, topology, recovery and independent-assurance evaluation for one database.", Attributes: map[string]schema.Attribute{
		"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
		"database":    schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"result_json": schema.StringAttribute{Computed: true, MarkdownDescription: "Canonical evaluation, checks, digest and claim_ready. Decode with `jsondecode()`."},
	}}
}
func (d *databaseResidencyEvaluationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseResidencyEvaluationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out json.RawMessage
	if err := d.c.Get(ctx, client.OpEvaluateDatabaseResidency, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString()}, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Evaluating database residency failed", err)
		return
	}
	m.ResultJSON = types.StringValue(string(out))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

type databaseConnectionReconciliationDataSource struct{ dsBase }
type databaseConnectionReconciliationModel struct {
	Environment  types.String `tfsdk:"environment"`
	Database     types.String `tfsdk:"database"`
	ConnectionID types.String `tfsdk:"connection_id"`
	ResultJSON   types.String `tfsdk:"result_json"`
}

func newDatabaseConnectionReconciliationDataSource() datasource.DataSource {
	return &databaseConnectionReconciliationDataSource{}
}
func (d *databaseConnectionReconciliationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_connection_reconciliation"
}
func (d *databaseConnectionReconciliationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: "Pure connection-plan reconciliation. It detects network overlap, missing evidence and digest drift without changing routes.", Attributes: map[string]schema.Attribute{
		"environment":   schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
		"database":      schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(databaseControlDatabaseRE, "a database name")}},
		"connection_id": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(databaseControlConnectionRE, "a connection intent id")}},
		"result_json":   schema.StringAttribute{Computed: true, MarkdownDescription: "Canonical reconciliation, TCP reachability, pinned TLS server identity, selected candidate, blockers, drift and digest. Decode with `jsondecode()`."},
	}}
}
func (d *databaseConnectionReconciliationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m databaseConnectionReconciliationModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out json.RawMessage
	if err := d.c.Get(ctx, client.OpReconcileDatabaseConnection, client.Params{"env": m.Environment.ValueString(), "db": m.Database.ValueString(), "dbconnection": m.ConnectionID.ValueString()}, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reconciling database connection failed", err)
		return
	}
	m.ResultJSON = types.StringValue(string(out))
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
