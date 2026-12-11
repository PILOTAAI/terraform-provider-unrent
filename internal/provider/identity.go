package provider

// P22 A7 (docs/terraform-v2.md): a resource identity for every resource (Terraform and OpenTofu 1.12+). An import block
// can name a resource by its parts, e.g. identity = { environment = "production", name = "web" }, and the identity is
// written to the state after every create, read and update.
//
// One wrapper does it for every resource, so no resource repeats it: withIdentity declares the identity schema from
// string attributes the resource already has, copies their values from the state into the identity after Create, Read
// and Update, and turns an import by identity into the resource's own import id (so its own validation applies). The
// wrapper forwards every optional interface the framework looks for; a new optional interface a resource implements
// must be forwarded here too (TestWrappedResourcesKeepTheirInterfaces checks the ones in use).

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// idAttr is one identity attribute: a string attribute of the resource, required for import unless optional.
type idAttr struct {
	name     string
	optional bool
}

func idAttrs(names ...string) []idAttr {
	out := make([]idAttr, len(names))
	for i, n := range names {
		out[i] = idAttr{name: n}
	}
	return out
}

// identified wraps a resource with its identity.
type identified struct {
	resource.Resource
	attrs []idAttr
	// importID builds the resource's own import id from identity values (default: the values joined by "/").
	importID func(v map[string]string) string
}

// withIdentity returns a constructor of the resource with an identity made of these attributes.
func withIdentity(newR func() resource.Resource, attrs []idAttr, importID func(map[string]string) string) func() resource.Resource {
	return func() resource.Resource { return &identified{Resource: newR(), attrs: attrs, importID: importID} }
}

func (w *identified) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	attrs := map[string]identityschema.Attribute{}
	for _, a := range w.attrs {
		attrs[a.name] = identityschema.StringAttribute{RequiredForImport: !a.optional, OptionalForImport: a.optional}
	}
	resp.IdentitySchema = identityschema.Schema{Attributes: attrs}
}

// sync copies the identity attributes from the state into the identity (nothing when the resource is gone).
func (w *identified) sync(ctx context.Context, st tfsdk.State, id *tfsdk.ResourceIdentity) {
	if id == nil || st.Raw.IsNull() {
		return
	}
	for _, a := range w.attrs {
		var v types.String
		if diags := st.GetAttribute(ctx, path.Root(a.name), &v); diags.HasError() {
			continue
		}
		_ = id.SetAttribute(ctx, path.Root(a.name), v)
	}
}

func (w *identified) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	w.Resource.Create(ctx, req, resp)
	w.sync(ctx, resp.State, resp.Identity)
}

func (w *identified) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	w.Resource.Read(ctx, req, resp)
	w.sync(ctx, resp.State, resp.Identity)
}

func (w *identified) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	w.Resource.Update(ctx, req, resp)
	w.sync(ctx, resp.State, resp.Identity)
}

// ImportState: by id as before; by identity, the identity's values become the resource's own import id.
func (w *identified) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	in, ok := w.Resource.(resource.ResourceWithImportState)
	if !ok {
		resp.Diagnostics.AddError("Import is not supported", "This resource cannot be imported.")
		return
	}
	if req.ID == "" && req.Identity != nil && !req.Identity.Raw.IsNull() {
		v := map[string]string{}
		for _, a := range w.attrs {
			var s types.String
			resp.Diagnostics.Append(req.Identity.GetAttribute(ctx, path.Root(a.name), &s)...)
			if !s.IsNull() && !s.IsUnknown() {
				v[a.name] = s.ValueString()
			}
		}
		if resp.Diagnostics.HasError() {
			return
		}
		if w.importID != nil {
			req.ID = w.importID(v)
		} else {
			parts := make([]string, 0, len(w.attrs))
			for _, a := range w.attrs {
				parts = append(parts, v[a.name])
			}
			req.ID = strings.Join(parts, "/")
		}
	}
	in.ImportState(ctx, req, resp)
}

// The optional interfaces, forwarded when the resource has them.

func (w *identified) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if r, ok := w.Resource.(resource.ResourceWithConfigure); ok {
		r.Configure(ctx, req, resp)
	}
}

func (w *identified) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r, ok := w.Resource.(resource.ResourceWithModifyPlan); ok {
		r.ModifyPlan(ctx, req, resp)
	}
}

func (w *identified) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if r, ok := w.Resource.(resource.ResourceWithValidateConfig); ok {
		r.ValidateConfig(ctx, req, resp)
	}
}

func (w *identified) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	if r, ok := w.Resource.(resource.ResourceWithConfigValidators); ok {
		return r.ConfigValidators(ctx)
	}
	return nil
}

func (w *identified) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	if r, ok := w.Resource.(resource.ResourceWithUpgradeState); ok {
		return r.UpgradeState(ctx)
	}
	return nil
}

func (w *identified) MoveState(ctx context.Context) []resource.StateMover {
	if r, ok := w.Resource.(resource.ResourceWithMoveState); ok {
		return r.MoveState(ctx)
	}
	return nil
}
