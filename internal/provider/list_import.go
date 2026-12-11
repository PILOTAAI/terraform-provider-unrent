package provider

// P22 F (docs/terraform-v2.md §3.F): list resources for `terraform query` (Terraform 1.14 or later). Each lists the
// objects of one resource type through the API's list operation and returns each one's identity; with
// include_resource, each object is read exactly as `import` reads it (the resource's own ImportState, then Read), so
// `terraform query -generate-config-out` writes the same configuration an import would. OpenTofu has no list
// resources yet (opentofu/opentofu#3787): `unrent export` (the CLI) writes the same import blocks there.

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwlist "github.com/hashicorp/terraform-plugin-framework/list"
	listschema "github.com/hashicorp/terraform-plugin-framework/list/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// listImportItem is one object a list operation found: its identity values (in identity order) and its import id.
type listImportItem struct {
	identity map[string]string
	importID string
}

// listImportResource lists the objects of one resource type (by environment when the configuration names one).
type listImportResource struct {
	base
	suffix      string
	description string
	newResource func() resource.Resource
	find        func(ctx context.Context, c *client.Client, env string) ([]listImportItem, error)
}

type listImportConfig struct {
	Environment types.String `tfsdk:"environment"`
}

var (
	_ fwlist.ListResource              = (*listImportResource)(nil)
	_ fwlist.ListResourceWithConfigure = (*listImportResource)(nil)
)

func (l *listImportResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + l.suffix
}

func (l *listImportResource) ListResourceConfigSchema(_ context.Context, _ fwlist.ListResourceSchemaRequest, resp *fwlist.ListResourceSchemaResponse) {
	resp.Schema = listschema.Schema{
		MarkdownDescription: l.description,
		Attributes: map[string]listschema.Attribute{
			"environment": listschema.StringAttribute{Optional: true, Validators: []validator.String{envValidator()}, MarkdownDescription: "Only this environment's objects (default: every environment the token can read)."},
		},
	}
}

func (l *listImportResource) List(ctx context.Context, req fwlist.ListRequest, stream *fwlist.ListResultsStream) {
	var cfg listImportConfig
	if diags := req.Config.Get(ctx, &cfg); diags.HasError() {
		stream.Results = fwlist.ListResultsStreamDiagnostics(diags)
		return
	}
	if l.c == nil {
		var diags diag.Diagnostics
		diags.AddError("The provider is not configured", "A list needs the provider's API client.")
		stream.Results = fwlist.ListResultsStreamDiagnostics(diags)
		return
	}
	items, err := l.find(ctx, l.c, str(cfg.Environment))
	if err != nil {
		var diags diag.Diagnostics
		fail(&diags, "Listing "+strings.TrimPrefix(l.suffix, "_")+" objects failed", err)
		stream.Results = fwlist.ListResultsStreamDiagnostics(diags)
		return
	}
	stream.Results = func(push func(fwlist.ListResult) bool) {
		for i, it := range items {
			if req.Limit > 0 && int64(i) >= req.Limit {
				return
			}
			res := req.NewListResult(ctx)
			res.DisplayName = it.importID
			for k, v := range it.identity {
				res.Diagnostics.Append(res.Identity.SetAttribute(ctx, path.Root(k), v)...)
			}
			if req.IncludeResource && !res.Diagnostics.HasError() {
				raw, diags := listImportRead(ctx, l.c, l.newResource(), req, it.importID)
				res.Diagnostics.Append(diags...)
				if raw != nil {
					res.Resource.Raw = *raw
				}
			}
			if !push(res) {
				return
			}
		}
	}
}

// listImportRead reads one object as `import` does: the resource's ImportState from the id, then its Read.
func listImportRead(ctx context.Context, c *client.Client, r resource.Resource, req fwlist.ListRequest, id string) (*tftypes.Value, diag.Diagnostics) {
	var diags diag.Diagnostics
	if rc, ok := r.(resource.ResourceWithConfigure); ok {
		var cr resource.ConfigureResponse
		rc.Configure(ctx, resource.ConfigureRequest{ProviderData: c}, &cr)
		diags.Append(cr.Diagnostics...)
	}
	in, ok := r.(resource.ResourceWithImportState)
	if !ok || diags.HasError() {
		diags.AddError("Not importable", "This resource cannot be imported.")
		return nil, diags
	}
	empty := tfsdk.State{Schema: req.ResourceSchema, Raw: tftypes.NewValue(req.ResourceSchema.Type().TerraformType(ctx), nil)}
	imp := resource.ImportStateResponse{State: empty}
	in.ImportState(ctx, resource.ImportStateRequest{ID: id}, &imp)
	diags.Append(imp.Diagnostics...)
	if diags.HasError() {
		return nil, diags
	}
	rd := resource.ReadResponse{State: imp.State}
	r.Read(ctx, resource.ReadRequest{State: imp.State}, &rd)
	diags.Append(rd.Diagnostics...)
	if diags.HasError() || rd.State.Raw.IsNull() {
		if !diags.HasError() {
			diags.AddError("Gone while listing", id+" no longer exists.")
		}
		return nil, diags
	}
	return &rd.State.Raw, diags
}

// listImportQuery is the env query of a list operation ("" lists every environment).
func listImportQuery(env string) map[string][]string {
	if env == "" {
		return nil
	}
	return map[string][]string{"env": {env}}
}
