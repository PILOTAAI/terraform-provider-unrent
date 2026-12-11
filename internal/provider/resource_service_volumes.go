package provider

// unrent_service_volumes owns the complete set of app-volume mounts a service will receive on its next deploy. The
// control plane validates again that each volume is ready and colocated with the service. Keeping mounts separate from
// unrent_service avoids coupling the volume lifecycle to deploy/image changes and gives imports a stable natural id.

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	serviceVolumeMountType = types.ObjectType{AttrTypes: map[string]attr.Type{"volume": types.StringType, "path": types.StringType}}
	mountPathRe            = regexp.MustCompile(`^/[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+){0,15}$`)
	mountDeniedRe          = regexp.MustCompile(`^/(proc|sys|dev|run|etc|bin|sbin|lib|lib64|usr|boot|\.unrent)(/|$)`)
)

type serviceVolumesResource struct{ base }

func newServiceVolumesResource() resource.Resource { return &serviceVolumesResource{} }

type serviceVolumesModel struct {
	ID          types.String `tfsdk:"id"`
	Environment types.String `tfsdk:"environment"`
	Service     types.String `tfsdk:"service"`
	Mounts      types.Set    `tfsdk:"mounts"`
}

type serviceVolumeMountModel struct {
	Volume types.String `tfsdk:"volume"`
	Path   types.String `tfsdk:"path"`
}

type serviceVolumesAPI struct {
	Volumes []struct {
		Volume string `json:"volume"`
		Path   string `json:"path"`
	} `json:"volumes"`
}

func (r *serviceVolumesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_volumes"
}

func (r *serviceVolumesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The complete set of app volumes mounted by a service on its next deploy. Each volume must be ready, in the same environment and on the same server as the service. The resource owns all mounts: console changes appear as drift and the next apply restores this set. Destroying it clears every mount; it does not delete the volumes.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`<environment>/<service>`."},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"service":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}},
			"mounts": schema.SetNestedAttribute{
				Required: true, Validators: []validator.Set{setvalidator.SizeAtMost(8)},
				MarkdownDescription: "Up to eight mounts. Paths must be unique absolute app paths and cannot be system directories. An empty set clears all mounts.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"volume": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthAtMost(41), stringvalidator.RegexMatches(volumeRe, "a volume name")}},
					"path":   schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(mountPathRe, "an absolute app path of at most 16 segments")}},
				}},
			},
		},
	}
}

func (r *serviceVolumesResource) mounts(ctx context.Context, set types.Set) ([]serviceVolumeMountModel, error) {
	var mounts []serviceVolumeMountModel
	if d := set.ElementsAs(ctx, &mounts, false); d.HasError() {
		return nil, fmt.Errorf("mounts: %v", d)
	}
	sort.Slice(mounts, func(i, j int) bool { return mounts[i].Path.ValueString() < mounts[j].Path.ValueString() })
	return mounts, nil
}

func (r *serviceVolumesResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m serviceVolumesModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Mounts) {
		return
	}
	mounts, err := r.mounts(ctx, m.Mounts)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("mounts"), "Invalid mounts", err.Error())
		return
	}
	seen := map[string]bool{}
	for _, mount := range mounts {
		if mount.Path.IsUnknown() {
			continue
		}
		p := mount.Path.ValueString()
		if mountDeniedRe.MatchString(p) || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") || strings.Contains(p, "/./") || strings.HasSuffix(p, "/.") {
			resp.Diagnostics.AddAttributeError(path.Root("mounts"), "System paths cannot be mounted", p+" is reserved; choose an application data path such as /var/lib/app or /data.")
		}
		if seen[p] {
			resp.Diagnostics.AddAttributeError(path.Root("mounts"), "Mount paths must be unique", p+" is used more than once.")
		}
		seen[p] = true
	}
}

func (r *serviceVolumesResource) params(m *serviceVolumesModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}
}

func (r *serviceVolumesResource) read(ctx context.Context, m *serviceVolumesModel) error {
	var out serviceVolumesAPI
	if err := r.c.Get(ctx, client.OpGetServiceVolumes, r.params(m), nil, &out); err != nil {
		return err
	}
	mounts := make([]serviceVolumeMountModel, 0, len(out.Volumes))
	for _, v := range out.Volumes {
		mounts = append(mounts, serviceVolumeMountModel{Volume: types.StringValue(v.Volume), Path: types.StringValue(v.Path)})
	}
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Service.ValueString())
	m.Mounts, _ = types.SetValueFrom(ctx, serviceVolumeMountType, mounts)
	return nil
}

func (r *serviceVolumesResource) put(ctx context.Context, m *serviceVolumesModel, mounts []serviceVolumeMountModel) error {
	values := make([]map[string]any, 0, len(mounts))
	for _, mount := range mounts {
		values = append(values, map[string]any{"volume": mount.Volume.ValueString(), "path": mount.Path.ValueString()})
	}
	_, err := r.c.Do(ctx, client.OpSetServiceVolumes, r.params(m), map[string]any{"volumes": values}, &serviceVolumesAPI{})
	return err
}

func (r *serviceVolumesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serviceVolumesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mounts, err := r.mounts(ctx, m.Mounts)
	if err == nil {
		err = r.put(ctx, &m, mounts)
	}
	if err == nil {
		err = r.read(ctx, &m)
	}
	if err != nil {
		fail(&resp.Diagnostics, "Setting the service's volume mounts failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceVolumesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serviceVolumesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.read(ctx, &m); client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
	} else if err != nil {
		fail(&resp.Diagnostics, "Reading the service's volume mounts failed", err)
	} else {
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
}

func (r *serviceVolumesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m serviceVolumesModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mounts, err := r.mounts(ctx, m.Mounts)
	if err == nil {
		err = r.put(ctx, &m, mounts)
	}
	if err == nil {
		err = r.read(ctx, &m)
	}
	if err != nil {
		fail(&resp.Diagnostics, "Changing the service's volume mounts failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceVolumesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serviceVolumesModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Clearing the service's volume mounts failed", err)
	}
}

func (r *serviceVolumesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<service>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
