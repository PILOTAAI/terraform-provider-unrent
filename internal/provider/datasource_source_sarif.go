package provider

import (
	"context"
	"encoding/json"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type sourceSarifDataSource struct{ dsBase }

func newSourceSarifDataSource() datasource.DataSource { return &sourceSarifDataSource{} }

type sourceSarifModel struct {
	Environment types.String `tfsdk:"environment"`
	Service     types.String `tfsdk:"service"`
	Commit      types.String `tfsdk:"commit"`
	SARIFJSON   types.String `tfsdk:"sarif_json"`
}

func (d *sourceSarifDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_source_sarif"
}

func (d *sourceSarifDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A SARIF 2.1.0 export of current source findings last reported for a specific commit.",
		Attributes: map[string]schema.Attribute{
			"environment": schema.StringAttribute{Required: true, MarkdownDescription: "The service's environment.", Validators: []validator.String{stringvalidator.RegexMatches(envRe, "an environment name")}},
			"service":     schema.StringAttribute{Required: true, MarkdownDescription: "The service name.", Validators: []validator.String{stringvalidator.RegexMatches(nameRe, "a service name")}},
			"commit":      schema.StringAttribute{Required: true, MarkdownDescription: "The 40-character commit SHA.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[0-9a-f]{40}$`), "a lowercase Git commit SHA")}},
			"sarif_json":  schema.StringAttribute{Computed: true, MarkdownDescription: "SARIF JSON. Reports contain advisory findings and carry a truncation marker when applicable."},
		},
	}
}

func (d *sourceSarifDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model sourceSarifModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out json.RawMessage
	path := client.Params{"env": model.Environment.ValueString(), "name": model.Service.ValueString()}
	query := url.Values{"commit": {model.Commit.ValueString()}}
	if err := d.c.Get(ctx, client.OpExportSarif, path, query, &out); err != nil {
		fail(&resp.Diagnostics, "Reading source findings failed", err)
		return
	}
	model.SARIFJSON = types.StringValue(string(out))
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
