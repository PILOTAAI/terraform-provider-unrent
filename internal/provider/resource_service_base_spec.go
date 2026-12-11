package provider

// unrent_service_base_spec owns the project-level base of one service. Every
// environment that has not overridden a field follows this value.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

type serviceBaseSpecResource struct{ base }

func newServiceBaseSpecResource() resource.Resource { return &serviceBaseSpecResource{} }

type baseHealthModel struct {
	Type types.String `tfsdk:"type"`
	Path types.String `tfsdk:"path"`
}

type serviceBaseSpecModel struct {
	ID         types.String     `tfsdk:"id"`
	ProjectID  types.String     `tfsdk:"project_id"`
	Service    types.String     `tfsdk:"service"`
	Port       types.Int64      `tfsdk:"port"`
	MemoryMB   types.Int64      `tfsdk:"memory_mb"`
	Health     *baseHealthModel `tfsdk:"health"`
	RootDir    types.String     `tfsdk:"root_dir"`
	Dockerfile types.String     `tfsdk:"dockerfile"`
	WatchPaths types.List       `tfsdk:"watch_paths"`
	Isolation  types.String     `tfsdk:"isolation"`
	GPU        *gpuModel        `tfsdk:"gpu"`
}

type serviceBaseSpecAPI struct {
	Port     int64  `json:"port"`
	MemoryMB *int64 `json:"memory_mb"`
	Health   struct {
		Type string `json:"type"`
		Path string `json:"path"`
	} `json:"health"`
	RootDir    *string  `json:"root_dir"`
	Dockerfile *string  `json:"dockerfile"`
	Watch      []string `json:"watch"`
	Isolation  string   `json:"isolation"`
	GPU        *gpuAPI  `json:"gpu"`
}

func (r *serviceBaseSpecResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service_base_spec"
}

func (r *serviceBaseSpecResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	attrs := map[string]schema.Attribute{
		"id":         schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"project_id": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{projectValidator()}},
		"service":    schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}},
		"port":       schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 65535)}},
		"memory_mb": schema.Int64Attribute{
			Optional: true, Computed: true, Validators: []validator.Int64{int64validator.Between(64, 262144)},
			MarkdownDescription: "The base memory limit in MiB; null means no limit.",
		},
		"health": schema.SingleNestedAttribute{
			Required: true,
			Attributes: map[string]schema.Attribute{
				"type": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("tcp", "http")}},
				"path": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^/[A-Za-z0-9._~/?=&%-]{0,200}$`), "a path beginning with /")}},
			},
		},
		"root_dir":   schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The repository root directory; null means its root."},
		"dockerfile": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The Dockerfile path; null lets the builder choose."},
		"watch_paths": schema.ListAttribute{
			Optional: true, Computed: true, ElementType: types.StringType,
			Validators: []validator.List{listvalidator.SizeAtMost(20), listvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexpMust(`^!?[A-Za-z0-9_.*?/{}\[\],-]{1,200}$`), "a relative path glob"))},
		},
		"isolation": schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{stringvalidator.OneOf("standard", "strict", "compat")}},
	}
	attrs["gpu"] = serviceBuildAttributes()["gpu"]
	resp.Schema = schema.Schema{
		MarkdownDescription: "The project-level base specification of one service. Every environment without an override follows changes to this resource; environment and unrent.toml overrides remain in place. Removing the resource stops managing the base but does not mutate it, because a service always has a base. Needs a developer in the project; a change reaching production or protected build inputs needs an admin.",
		Attributes:          attrs,
	}
}

func (r *serviceBaseSpecResource) params(m *serviceBaseSpecModel) client.Params {
	return client.Params{"project": m.ProjectID.ValueString(), "name": m.Service.ValueString()}
}

func (r *serviceBaseSpecResource) set(ctx context.Context, m *serviceBaseSpecModel, a *serviceBaseSpecAPI) {
	m.ID = types.StringValue(m.ProjectID.ValueString() + "/" + m.Service.ValueString())
	m.Port = types.Int64Value(a.Port)
	m.MemoryMB = types.Int64PointerValue(a.MemoryMB)
	m.Health = &baseHealthModel{Type: types.StringValue(a.Health.Type), Path: types.StringNull()}
	if a.Health.Path != "" {
		m.Health.Path = types.StringValue(a.Health.Path)
	}
	m.RootDir = types.StringPointerValue(a.RootDir)
	m.Dockerfile = types.StringPointerValue(a.Dockerfile)
	m.WatchPaths, _ = types.ListValueFrom(ctx, types.StringType, a.Watch)
	m.Isolation = types.StringValue(a.Isolation)
	m.GPU = nil
	if a.GPU != nil {
		m.GPU = gpuFromAPI(a.GPU)
	}
}

func baseSpecBody(ctx context.Context, m *serviceBaseSpecModel) map[string]any {
	spec := map[string]any{"port": m.Port.ValueInt64()}
	if m.Health != nil {
		h := map[string]any{"type": m.Health.Type.ValueString()}
		if p := str(m.Health.Path); p != "" {
			h["path"] = p
		}
		spec["health"] = h
	}
	if !m.MemoryMB.IsUnknown() {
		if m.MemoryMB.IsNull() {
			spec["memory_mb"] = nil
		} else {
			spec["memory_mb"] = m.MemoryMB.ValueInt64()
		}
	}
	for name, value := range map[string]types.String{"root_dir": m.RootDir, "dockerfile": m.Dockerfile} {
		if !value.IsUnknown() {
			if value.IsNull() {
				spec[name] = nil
			} else {
				spec[name] = value.ValueString()
			}
		}
	}
	if !m.WatchPaths.IsUnknown() {
		spec["watch"] = strList(ctx, m.WatchPaths)
	}
	if !m.Isolation.IsUnknown() && !m.Isolation.IsNull() {
		spec["isolation"] = m.Isolation.ValueString()
	}
	if m.GPU != nil {
		spec["gpu"] = gpuBody(ctx, m.GPU)
	}
	return map[string]any{"spec": spec}
}

func (r *serviceBaseSpecResource) get(ctx context.Context, m *serviceBaseSpecModel) error {
	var out struct {
		Base serviceBaseSpecAPI `json:"base"`
	}
	if err := r.c.Get(ctx, client.OpGetBaseSpec, r.params(m), nil, &out); err != nil {
		return err
	}
	r.set(ctx, m, &out.Base)
	return nil
}

func (r *serviceBaseSpecResource) put(ctx context.Context, m *serviceBaseSpecModel) error {
	var out struct {
		Base serviceBaseSpecAPI `json:"base"`
	}
	if _, err := r.c.Do(ctx, client.OpSetBaseSpec, r.params(m), baseSpecBody(ctx, m), &out); err != nil {
		return err
	}
	r.set(ctx, m, &out.Base)
	return nil
}

func (r *serviceBaseSpecResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serviceBaseSpecModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the service base specification failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceBaseSpecResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serviceBaseSpecModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.get(ctx, &m)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the service base specification failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceBaseSpecResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m serviceBaseSpecModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the service base specification failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serviceBaseSpecResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *serviceBaseSpecResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := splitID(req.ID, 2, "<project_id>/<service>", &resp.Diagnostics)
	if parts == nil || !projectRe.MatchString(parts[0]) || !nameRe.MatchString(parts[1]) {
		if parts != nil {
			resp.Diagnostics.AddError("Invalid import id", "expected <project_id>/<service>, got "+req.ID)
		}
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
