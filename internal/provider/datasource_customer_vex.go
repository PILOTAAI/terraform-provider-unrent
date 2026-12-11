package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// Reads the exact-incarnation issuer registry and accepted customer OpenVEX metadata. Trust mutations use the
// console's passkey flow; Terraform never creates or revokes a signing authority.
type customerVexDataSource struct{ dsBase }

func newCustomerVexDataSource() datasource.DataSource { return &customerVexDataSource{} }

type customerVexModel struct {
	Environment   types.String `tfsdk:"environment"`
	Service       types.String `tfsdk:"service"`
	IssuersJSON   types.String `tfsdk:"issuers_json"`
	DocumentsJSON types.String `tfsdk:"documents_json"`
}

func (d *customerVexDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_customer_vex"
}

func (d *customerVexDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A service incarnation's passkey-registered customer OpenVEX issuers and immutable accepted document metadata. Use `jsondecode` to inspect the JSON. Terraform cannot register or revoke issuer keys.",
		Attributes: map[string]schema.Attribute{
			"environment":    schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}},
			"service":        schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}},
			"issuers_json":   schema.StringAttribute{Computed: true, MarkdownDescription: "Issuer keys, exact scope and revocation status."},
			"documents_json": schema.StringAttribute{Computed: true, MarkdownDescription: "Accepted signed document IDs, digests and acceptance times."},
		},
	}
}

func (d *customerVexDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model customerVexModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	path := client.Params{"env": model.Environment.ValueString(), "name": model.Service.ValueString()}
	var issuers, documents json.RawMessage
	if err := d.c.Get(ctx, client.OpListCustomerVexIssuers, path, nil, &issuers); err != nil {
		fail(&resp.Diagnostics, "Reading customer OpenVEX issuers failed", err)
		return
	}
	if err := d.c.Get(ctx, client.OpListCustomerVexDocuments, path, nil, &documents); err != nil {
		fail(&resp.Diagnostics, "Reading customer OpenVEX documents failed", err)
		return
	}
	model.IssuersJSON = types.StringValue(string(issuers))
	model.DocumentsJSON = types.StringValue(string(documents))
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
