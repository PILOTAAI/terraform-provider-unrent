package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type sharedConfigLinkDataSource struct{ dsBase }

func newSharedConfigLinkDataSource() datasource.DataSource { return &sharedConfigLinkDataSource{} }

type sharedConfigLinkModel struct {
	Environment   types.String `tfsdk:"environment"`
	Service       types.String `tfsdk:"service"`
	Group         types.String `tfsdk:"group_id"`
	Entry         types.String `tfsdk:"entry"`
	Alias         types.String `tfsdk:"alias"`
	PinnedVersion types.Int64  `tfsdk:"pinned_version"`
	Kind          types.String `tfsdk:"kind"`
	ConfigVersion types.Int64  `tfsdk:"config_version"`
}

type effectiveSharedLink struct {
	Name          string `json:"name"`
	From          string `json:"from"`
	Kind          string `json:"kind"`
	Group         string `json:"group"`
	Entry         string `json:"entry"`
	PinnedVersion *int64 `json:"pinned_version"`
}

type effectiveConfigAPI struct {
	Version int64                 `json:"version"`
	Vars    []effectiveSharedLink `json:"vars"`
}

func (d *sharedConfigLinkDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_shared_config_link"
}

func (d *sharedConfigLinkDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Assert an effective, published shared configuration link for a service. The link is published through an authorized Unrent workflow. Terraform reads metadata and never receives values or ciphertext.",
		Attributes: map[string]schema.Attribute{
			"environment":    schema.StringAttribute{Required: true, MarkdownDescription: "Service environment."},
			"service":        schema.StringAttribute{Required: true, MarkdownDescription: "Service name."},
			"group_id":       schema.StringAttribute{Required: true, MarkdownDescription: "Shared configuration group ID."},
			"entry":          schema.StringAttribute{Required: true, MarkdownDescription: "Entry name in the group."},
			"alias":          schema.StringAttribute{Required: true, MarkdownDescription: "Effective runtime variable name."},
			"pinned_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Expected pinned group revision. Omit it to require a link tracking the published version."},
			"kind":           schema.StringAttribute{Computed: true, MarkdownDescription: "Entry type: plain, secret or ref."},
			"config_version": schema.Int64Attribute{Computed: true, MarkdownDescription: "The service's desired configuration version."},
		},
	}
}

func (d *sharedConfigLinkDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var want sharedConfigLinkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &want)...)
	if resp.Diagnostics.HasError() {
		return
	}
	params := client.Params{"env": want.Environment.ValueString(), "name": want.Service.ValueString()}
	var result effectiveConfigAPI
	if err := d.c.Get(ctx, client.OpGetEffectiveConfigStatus, params, nil, &result); err != nil {
		fail(&resp.Diagnostics, "Reading effective shared configuration failed", err)
		return
	}
	for _, item := range result.Vars {
		if want.matches(item) {
			want.Kind = types.StringValue(item.Kind)
			want.ConfigVersion = types.Int64Value(result.Version)
			resp.Diagnostics.Append(resp.State.Set(ctx, &want)...)
			return
		}
	}
	resp.Diagnostics.AddError("Shared configuration link is missing", fmt.Sprintf("Publish %s/%s as %s for %s/%s with the requested pin and resolve any local or layer override.",
		want.Group.ValueString(), want.Entry.ValueString(), want.Alias.ValueString(), want.Environment.ValueString(), want.Service.ValueString()))
}

func (want sharedConfigLinkModel) matches(item effectiveSharedLink) bool {
	return item.From == "shared" && item.Group == want.Group.ValueString() && item.Entry == want.Entry.ValueString() && item.Name == want.Alias.ValueString() &&
		want.PinnedVersion.Equal(types.Int64PointerValue(item.PinnedVersion)) && (item.Kind == "plain" || item.Kind == "secret" || item.Kind == "ref")
}
