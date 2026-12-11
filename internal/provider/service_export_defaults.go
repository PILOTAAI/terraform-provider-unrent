package provider

// P22 F: export. A builder and watch paths are a repository service's, so an image service refuses them, but not
// their defaults: the provider reads `builder = "auto"` and `watch_paths = []` for every service, and the
// configuration that `tofu plan -generate-config-out` (and `unrent export`) writes from an import carries them. The
// message is the one resourcevalidator.Conflicting gave before.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type serviceImageDefaultsValidator struct{}

var _ resource.ConfigValidator = serviceImageDefaultsValidator{}

func (serviceImageDefaultsValidator) Description(context.Context) string {
	return "an image service has no builder (other than auto) and no watch paths"
}

func (v serviceImageDefaultsValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (serviceImageDefaultsValidator) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var image, builder types.String
	var watch types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("image"), &image)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("builder"), &builder)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("watch_paths"), &watch)...)
	if resp.Diagnostics.HasError() || image.IsNull() {
		return
	}
	if !builder.IsNull() && (builder.IsUnknown() || builder.ValueString() != "auto") {
		resp.Diagnostics.AddAttributeError(path.Root("builder"), "Invalid Attribute Combination", "These attributes cannot be configured together: [image,builder]")
	}
	if !watch.IsNull() && (watch.IsUnknown() || len(watch.Elements()) > 0) {
		resp.Diagnostics.AddAttributeError(path.Root("watch_paths"), "Invalid Attribute Combination", "These attributes cannot be configured together: [image,watch_paths]")
	}
	// docs/builds.md §13.1, §13.2: an image service is not built.
	var mem types.Int64
	var args types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("build_memory_mb"), &mem)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("build_args"), &args)...)
	if !mem.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("build_memory_mb"), "Invalid Attribute Combination", "These attributes cannot be configured together: [image,build_memory_mb]")
	}
	if !args.IsNull() && (args.IsUnknown() || len(args.Elements()) > 0) {
		resp.Diagnostics.AddAttributeError(path.Root("build_args"), "Invalid Attribute Combination", "These attributes cannot be configured together: [image,build_args]")
	}
}
