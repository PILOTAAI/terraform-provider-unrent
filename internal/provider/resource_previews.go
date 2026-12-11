package provider

// P22 phase B (docs/terraform-v2.md §3.B): previews.
//
// unrent_preview_limits is the organisation's preview limits (one per organisation, like unrent_sandbox_settings):
// how many previews may be open and the memory of each and of its build. Destroying it puts the defaults back.
//
// unrent_preview_settings is one repository service's previews: on or off, the environment a preview's configuration
// is copied from, the secrets (by name) it may receive and the server it runs on. Destroying it turns previews of the
// service off and forgets the choices (open previews close with their pull requests, as in the console).

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The defaults of src/previews-do.ts DEFAULT_LIMITS (what a destroy puts back).
const (
	previewMaxOpen       = 5
	previewMemoryMB      = 512
	previewBuildMemoryMB = 1024
)

// ---------------------------------------------------------------- unrent_preview_limits

type previewLimitsResource struct{ base }

func newPreviewLimitsResource() resource.Resource { return &previewLimitsResource{} }

type previewLimitsModel struct {
	ID            types.String `tfsdk:"id"`
	MaxOpen       types.Int64  `tfsdk:"max_open"`
	MemoryMB      types.Int64  `tfsdk:"memory_mb"`
	BuildMemoryMB types.Int64  `tfsdk:"build_memory_mb"`
}

type previewLimitsAPI struct {
	MaxOpen       int64 `json:"max_open"`
	MemoryMB      int64 `json:"memory_mb"`
	BuildMemoryMB int64 `json:"build_memory_mb"`
}

func (r *previewLimitsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_preview_limits"
}

func (r *previewLimitsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's preview limits (one per organisation): how many preview environments may be open at once and the memory of each preview service and of its build. " +
			"The limits are the organisation's, for every project. Open previews keep running; the next build and deploy use the new limits. Destroying this resource puts the defaults back (5 open, 512 MiB, 1024 MiB). Needs an org admin and the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"max_open":        schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(previewMaxOpen), Validators: []validator.Int64{int64validator.Between(0, 20)}, MarkdownDescription: "Open previews in the organisation (0: none). Default 5."},
			"memory_mb":       schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(previewMemoryMB), Validators: []validator.Int64{int64validator.Between(64, 8192)}, MarkdownDescription: "Memory of each preview service, in MiB. Default 512."},
			"build_memory_mb": schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(previewBuildMemoryMB), Validators: []validator.Int64{int64validator.Between(256, 8192)}, MarkdownDescription: "Memory of a preview's build, in MiB. Default 1024."},
		},
	}
}

func (r *previewLimitsResource) set(m *previewLimitsModel, a *previewLimitsAPI) {
	m.ID = types.StringValue(r.c.Org + "/preview-limits")
	m.MaxOpen = types.Int64Value(a.MaxOpen)
	m.MemoryMB = types.Int64Value(a.MemoryMB)
	m.BuildMemoryMB = types.Int64Value(a.BuildMemoryMB)
}

func (r *previewLimitsResource) put(ctx context.Context, m *previewLimitsModel) error {
	var out struct {
		Limits previewLimitsAPI `json:"limits"`
	}
	b := map[string]any{"max_open": m.MaxOpen.ValueInt64(), "memory_mb": m.MemoryMB.ValueInt64(), "build_memory_mb": m.BuildMemoryMB.ValueInt64()}
	if _, err := r.c.Do(ctx, client.OpSetPreviewLimits, nil, b, &out); err != nil {
		return err
	}
	r.set(m, &out.Limits)
	return nil
}

func (r *previewLimitsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m previewLimitsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the preview limits failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *previewLimitsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m previewLimitsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the preview limits failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *previewLimitsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m previewLimitsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Limits previewLimitsAPI `json:"limits"`
	}
	if err := r.c.Get(ctx, client.OpGetPreviewLimits, nil, nil, &out); err != nil {
		fail(&resp.Diagnostics, "Reading the preview limits failed", err)
		return
	}
	r.set(&m, &out.Limits)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete puts the default limits back.
func (r *previewLimitsResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	b := map[string]any{"max_open": previewMaxOpen, "memory_mb": previewMemoryMB, "build_memory_mb": previewBuildMemoryMB}
	if _, err := r.c.Do(ctx, client.OpSetPreviewLimits, nil, b, nil); err != nil {
		fail(&resp.Diagnostics, "Putting the default preview limits back failed", err)
	}
}

func (r *previewLimitsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---------------------------------------------------------------- unrent_preview_settings

type previewSettingsResource struct{ base }

func newPreviewSettingsResource() resource.Resource { return &previewSettingsResource{} }

type previewSettingsModel struct {
	ID           types.String `tfsdk:"id"`
	Environment  types.String `tfsdk:"environment"`
	Service      types.String `tfsdk:"service"`
	Enabled      types.Bool   `tfsdk:"enabled"`
	ConfigFrom   types.String `tfsdk:"config_from"`
	AllowSecrets types.Set    `tfsdk:"allow_secrets"`
	ServerID     types.String `tfsdk:"server_id"`
}

type previewSettingsAPI struct {
	Enabled      bool     `json:"enabled"`
	ConfigFrom   string   `json:"config_from"`
	AllowSecrets []string `json:"allow_secrets"`
	AgentID      *string  `json:"agent_id"`
}

func (r *previewSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_preview_settings"
}

func (r *previewSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Previews of one service built from a repository (GitHub, GitHub Enterprise Server, Bitbucket, GitLab or Gitea): each pull request against its branch gets a preview environment `pr-<number>` with a default hostname, built from the head commit, torn down when the pull request closes. " +
			"A preview copies the configuration of `config_from` without secrets, except the ones named in `allow_secrets`. Previews are refused for a preview environment and for a cardholder-data environment (PCI DSS). " +
			"How many may be open and their memory are the organisation's, in `unrent_preview_limits`. Destroying this resource turns previews of the service off. Needs an admin of the service's project and the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{envValidator()}},
			"service":     schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{nameValidator()}, MarkdownDescription: "A service built from a repository."},
			"enabled":     schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Pull requests get previews. Default true."},
			"config_from": schema.StringAttribute{Optional: true, Computed: true, Validators: []validator.String{envValidator()}, MarkdownDescription: "The environment whose configuration (variables and plain values) a preview copies. Default: the service's own environment."},
			"allow_secrets": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
				Validators:          []validator.Set{setvalidator.SizeAtMost(50), setvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexpMust(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`), "variable names"))},
				MarkdownDescription: "Names of the secrets a preview may receive (at most 50). Every other secret is left out: a preview runs code from a pull request.",
			},
			"server_id": schema.StringAttribute{Optional: true, Validators: []validator.String{agentValidator()}, MarkdownDescription: "The server previews run on. Default: the service's server."},
		},
	}
}

// ModifyPlan: config_from defaults to the service's own environment (what the API answers when none was chosen).
func (r *previewSettingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var cfg types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("config_from"), &cfg)...)
	var env types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("environment"), &env)...)
	if resp.Diagnostics.HasError() || !cfg.IsNull() || env.IsUnknown() {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("config_from"), env)...)
}

func (r *previewSettingsResource) set(ctx context.Context, m *previewSettingsModel, a *previewSettingsAPI) {
	m.ID = types.StringValue(m.Environment.ValueString() + "/" + m.Service.ValueString())
	m.Enabled = types.BoolValue(a.Enabled)
	m.ConfigFrom = types.StringValue(a.ConfigFrom)
	names := append([]string{}, a.AllowSecrets...)
	sort.Strings(names)
	m.AllowSecrets, _ = types.SetValueFrom(ctx, types.StringType, names)
	m.ServerID = nullStr(a.AgentID)
}

func (r *previewSettingsResource) put(ctx context.Context, m *previewSettingsModel) error {
	names := []string{}
	if !m.AllowSecrets.IsNull() && !m.AllowSecrets.IsUnknown() {
		if d := m.AllowSecrets.ElementsAs(ctx, &names, false); d.HasError() {
			return errorf("allow_secrets: %v", d)
		}
	}
	sort.Strings(names)
	from := str(m.ConfigFrom)
	if from == "" {
		from = m.Environment.ValueString()
	}
	var agent any
	if s := str(m.ServerID); s != "" {
		agent = s
	}
	b := map[string]any{"enabled": m.Enabled.ValueBool(), "config_from": from, "allow_secrets": names, "agent_id": agent}
	var out struct {
		Settings previewSettingsAPI `json:"settings"`
	}
	if _, err := r.c.Do(ctx, client.OpSetPreviewSettings, r.params(m), b, &out); err != nil {
		return err
	}
	r.set(ctx, m, &out.Settings)
	return nil
}

func (r *previewSettingsResource) params(m *previewSettingsModel) client.Params {
	return client.Params{"env": m.Environment.ValueString(), "name": m.Service.ValueString()}
}

func (r *previewSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m previewSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the preview settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *previewSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m previewSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the preview settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *previewSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m previewSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Settings previewSettingsAPI `json:"settings"`
	}
	err := r.c.Get(ctx, client.OpGetPreviewSettings, r.params(&m), nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the preview settings failed", err)
		return
	}
	r.set(ctx, &m, &out.Settings)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete turns previews of the service off and puts the other choices back to their defaults.
func (r *previewSettingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m previewSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b := map[string]any{"enabled": false, "config_from": m.Environment.ValueString(), "allow_secrets": []string{}, "agent_id": nil}
	_, err := r.c.Do(ctx, client.OpSetPreviewSettings, r.params(&m), b, nil)
	if client.IsNotFound(err) {
		return // the service is gone
	}
	if err != nil {
		fail(&resp.Diagnostics, "Turning previews off failed", err)
	}
}

func (r *previewSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<environment>/<service>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("environment"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
