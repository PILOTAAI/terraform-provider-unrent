package provider

// P22 B (docs/terraform-v2.md §3.B): the rest of a service's shape, in place. Replicas and the autoscale rule
// (PUT …/scale: app.scale on each server of a deployed service), the isolation profile, the GPU request and the
// watch paths (PUT …/spec, as port and memory are), and the builder of a repository service (PUT …/builder). The
// isolation profile and the GPU request apply at a deployment, not as config: an image service is deployed again with
// its image; a repository service takes them at its next build (the provider says so).

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var serviceBuilders = []string{"auto", "dockerfile", "compose", "railpack", "static", "cnb"}

type autoscaleModel struct {
	Min           types.Int64 `tfsdk:"min"`
	Max           types.Int64 `tfsdk:"max"`
	CPUUp         types.Int64 `tfsdk:"cpu_up"`
	CPUDown       types.Int64 `tfsdk:"cpu_down"`
	MemUp         types.Int64 `tfsdk:"mem_up"`
	MemDown       types.Int64 `tfsdk:"mem_down"`
	WindowS       types.Int64 `tfsdk:"window_s"`
	CooldownUpS   types.Int64 `tfsdk:"cooldown_up_s"`
	CooldownDownS types.Int64 `tfsdk:"cooldown_down_s"`
}

type gpuModel struct {
	Count        types.String `tfsdk:"count"`
	Capabilities types.Set    `tfsdk:"capabilities"`
	MinVRAMMB    types.Int64  `tfsdk:"min_vram_mb"`
}

// The API's answers (GET …/spec, …/scale, …/builder).
type serviceSpecAPI struct {
	Fields []struct {
		Field string          `json:"field"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
}

type scaleRuleAPI struct {
	Min           int64 `json:"min"`
	Max           int64 `json:"max"`
	CPUUp         int64 `json:"cpu_up"`
	CPUDown       int64 `json:"cpu_down"`
	MemUp         int64 `json:"mem_up"`
	MemDown       int64 `json:"mem_down"`
	WindowS       int64 `json:"window_s"`
	CooldownUpS   int64 `json:"cooldown_up_s"`
	CooldownDownS int64 `json:"cooldown_down_s"`
}

type serviceScaleAPI struct {
	Replicas  int64         `json:"replicas"`
	Autoscale *scaleRuleAPI `json:"autoscale"`
	Jobs      []string      `json:"jobs"`
}

type serviceBuilderAPI struct {
	Builder string `json:"builder"`
	// docs/builds.md §13.1, §13.2
	MemoryMB *int64            `json:"memory_mb"`
	Args     map[string]string `json:"args"`
}

type gpuAPI struct {
	Count        json.RawMessage `json:"count"`
	Capabilities []string        `json:"capabilities"`
	MinVRAMMB    *int64          `json:"min_vram_mb"`
}

func ruleInt(desc string, def, lo, hi int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Computed: true, Default: int64default.StaticInt64(def), MarkdownDescription: desc, Validators: []validator.Int64{int64validator.Between(lo, hi)}}
}

// serviceBuildAttributes are the P22 B attributes of unrent_service.
func serviceBuildAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"replicas": schema.Int64Attribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			MarkdownDescription: "Containers per server (1–20; the platform's is 1). Changed in place: a deployed service scales at once on each server, never above the server's memory. With `autoscale` it is clamped into the rule's range. Unset: left as it is.",
			Validators:          []validator.Int64{int64validator.Between(1, 20)},
		},
		"autoscale": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Autoscaling on each server from its own CPU and memory samples (docs/scaling.md §3). Removed: autoscaling stops and the count stays.",
			Attributes: map[string]schema.Attribute{
				"min":             schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 20)}},
				"max":             schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 20)}},
				"cpu_up":          ruleInt("Scale up when every sample of the window uses at least this percent of one CPU per replica.", 80, 1, 1000),
				"cpu_down":        ruleInt("Scale down when every sample is below this (and below mem_down).", 20, 0, 999),
				"mem_up":          ruleInt("Scale up at this percent of the memory limit.", 85, 1, 100),
				"mem_down":        ruleInt("Percent of the memory limit below which a replica may go.", 50, 0, 99),
				"window_s":        ruleInt("The window every sample must agree over, in seconds.", 180, 60, 3600),
				"cooldown_up_s":   ruleInt("Seconds between two scale-ups.", 120, 30, 86400),
				"cooldown_down_s": ruleInt("Seconds after a change before a scale-down.", 600, 60, 86400),
			},
		},
		"isolation": schema.StringAttribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "The isolation profile: `standard` (default), `strict` or `compat` (docs/isolation.md). It applies at a deployment: an image service is deployed again with its image; a repository service takes it at its next build. Admin in a production-tier environment.",
			Validators:          []validator.String{stringvalidator.OneOf("standard", "strict", "compat")},
		},
		"gpu": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "A GPU request (docs/gpu.md); every server of the service must have the GPUs, or the plan's apply says which has none. Applies at a deployment, as `isolation` does. Removed: no GPU.",
			Attributes: map[string]schema.Attribute{
				"count": schema.StringAttribute{Required: true, MarkdownDescription: "`1`–`16`, or `all`.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^(all|[1-9]|1[0-6])$`), "1–16 or all")}},
				"capabilities": schema.SetAttribute{
					Optional: true, ElementType: types.StringType, MarkdownDescription: "Of `gpu`, `utility` and `compute`.",
					Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(stringvalidator.OneOf("gpu", "utility", "compute"))},
				},
				"min_vram_mb": schema.Int64Attribute{Optional: true, MarkdownDescription: "The least memory each GPU must have, in MiB.", Validators: []validator.Int64{int64validator.Between(1, 2097152)}},
			},
		},
		"watch_paths": schema.ListAttribute{
			Optional: true, Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "A repository service builds only when a push changes a file matching one of these globs (up to 20; `[]`: every push). Changed in place.",
			Validators:          []validator.List{listvalidator.SizeAtMost(20), listvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexpMust(`^!?[A-Za-z0-9_.*?/{}\[\],-]{1,200}$`), "a path glob (letters, digits, _ . * ? / { } [ ] , -; ! negates)"), stringvalidator.RegexMatches(regexpMust(`^!?[^/]`), "relative (no leading /)"))},
		},
		"builder": schema.StringAttribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "How a repository service is built: `auto` (detected, the default), `dockerfile`, `compose`, `railpack`, `static` or `cnb`. Applies from the next build.",
			Validators:          []validator.String{stringvalidator.OneOf(serviceBuilders...)},
		},
		// ---------- docs/builds.md §13.1, §13.2 ----------
		"build_memory_mb": schema.Int64Attribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			MarkdownDescription: "The build's memory in MiB (256–16384), above the server's default budget of min(2 GiB, 50 % of RAM) up to its largest, 75 % of its RAM less 1 GiB: a larger value is refused, naming the largest the server gives. Applies from the next build. Unset: left as it is.",
			Validators:          []validator.Int64{int64validator.Between(256, 16384)},
		},
		"build_args": schema.MapAttribute{
			Optional: true, Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Build arguments: public values only (`NEXT_PUBLIC_*`, `VITE_*`, a public API URL, a publishable key), which end up in the image history. A name that looks like a secret (SECRET, PASSWORD, TOKEN, a KEY part outside a public prefix or a `_PUBLISHABLE_KEY`/`_PUBLIC_KEY` ending) is refused: such a value is a build secret (`unrent_service_build`). At most 50, one line of at most 4096 bytes each. Applies from the next build; `{}` removes them. Unset: left as it is.",
			Validators: []validator.Map{
				mapvalidator.SizeAtMost(50),
				mapvalidator.KeysAre(stringvalidator.RegexMatches(regexpMust(`^[A-Z][A-Z0-9_]{0,63}$`), "upper-case letters, digits and _, starting with a letter")),
				mapvalidator.ValueStringsAre(stringvalidator.LengthAtMost(4096)),
			},
		},
	}
}

// readExtras copies the service's spec extras, scale and builder from the API into the model.
func (r *serviceResource) readExtras(ctx context.Context, m *serviceModel) error {
	p := client.Params{"env": m.Environment.ValueString(), "name": m.Name.ValueString()}
	var spec serviceSpecAPI
	if err := r.c.Get(ctx, client.OpGetServiceSpec, p, nil, &spec); err != nil {
		return err
	}
	m.Isolation, m.GPU, m.WatchPaths = types.StringValue("standard"), nil, types.ListValueMust(types.StringType, []attr.Value{})
	readRuntime(m, &spec) // docs/scaling.md §12
	for _, f := range spec.Fields {
		switch f.Field {
		case "isolation":
			var s string
			if json.Unmarshal(f.Value, &s) == nil && s != "" {
				m.Isolation = types.StringValue(s)
			}
		case "watch":
			var w []string
			_ = json.Unmarshal(f.Value, &w)
			vals := make([]attr.Value, len(w))
			for i, x := range w {
				vals[i] = types.StringValue(x)
			}
			m.WatchPaths = types.ListValueMust(types.StringType, vals)
		case "gpu":
			var g *gpuAPI
			if json.Unmarshal(f.Value, &g) == nil && g != nil {
				m.GPU = gpuFromAPI(g)
			}
		}
	}
	var sc serviceScaleAPI
	if err := r.c.Get(ctx, client.OpGetServiceScale, p, nil, &sc); err != nil {
		return err
	}
	m.Replicas = types.Int64Value(sc.Replicas)
	m.Autoscale = nil
	if a := sc.Autoscale; a != nil {
		m.Autoscale = &autoscaleModel{Min: types.Int64Value(a.Min), Max: types.Int64Value(a.Max), CPUUp: types.Int64Value(a.CPUUp), CPUDown: types.Int64Value(a.CPUDown), MemUp: types.Int64Value(a.MemUp), MemDown: types.Int64Value(a.MemDown),
			WindowS: types.Int64Value(a.WindowS), CooldownUpS: types.Int64Value(a.CooldownUpS), CooldownDownS: types.Int64Value(a.CooldownDownS)}
	}
	var b serviceBuilderAPI
	if err := r.c.Get(ctx, client.OpGetServiceBuilder, p, nil, &b); err != nil {
		return err
	}
	m.Builder = types.StringValue(b.Builder)
	m.BuildMemoryMB = types.Int64Null()
	if b.MemoryMB != nil {
		m.BuildMemoryMB = types.Int64Value(*b.MemoryMB)
	}
	args := map[string]attr.Value{}
	for k, v := range b.Args {
		args[k] = types.StringValue(v)
	}
	m.BuildArgs = types.MapValueMust(types.StringType, args)
	return nil
}

func gpuFromAPI(g *gpuAPI) *gpuModel {
	out := &gpuModel{Count: types.StringValue("all"), Capabilities: types.SetNull(types.StringType), MinVRAMMB: types.Int64Null()}
	var n int64
	if json.Unmarshal(g.Count, &n) == nil {
		out.Count = types.StringValue(strconv.FormatInt(n, 10))
	}
	if len(g.Capabilities) > 0 {
		vals := make([]attr.Value, len(g.Capabilities))
		for i, c := range g.Capabilities {
			vals[i] = types.StringValue(c)
		}
		out.Capabilities = types.SetValueMust(types.StringType, vals)
	}
	if g.MinVRAMMB != nil {
		out.MinVRAMMB = types.Int64Value(*g.MinVRAMMB)
	}
	return out
}

func gpuBody(ctx context.Context, g *gpuModel) any {
	if g == nil {
		return nil
	}
	b := map[string]any{"count": "all"}
	if c := g.Count.ValueString(); c != "all" {
		n, _ := strconv.ParseInt(c, 10, 64)
		b["count"] = n
	}
	if !g.Capabilities.IsNull() && !g.Capabilities.IsUnknown() {
		var caps []string
		g.Capabilities.ElementsAs(ctx, &caps, false)
		b["capabilities"] = caps
	}
	if !g.MinVRAMMB.IsNull() && !g.MinVRAMMB.IsUnknown() {
		b["min_vram_mb"] = g.MinVRAMMB.ValueInt64()
	}
	return b
}

func sameGPU(a, b *gpuModel) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Count.Equal(b.Count) && a.Capabilities.Equal(b.Capabilities) && a.MinVRAMMB.Equal(b.MinVRAMMB)
}

func sameAutoscale(a, b *autoscaleModel) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Min.Equal(b.Min) && a.Max.Equal(b.Max) && a.CPUUp.Equal(b.CPUUp) && a.CPUDown.Equal(b.CPUDown) && a.MemUp.Equal(b.MemUp) && a.MemDown.Equal(b.MemDown) &&
		a.WindowS.Equal(b.WindowS) && a.CooldownUpS.Equal(b.CooldownUpS) && a.CooldownDownS.Equal(b.CooldownDownS)
}

func autoscaleBody(a *autoscaleModel) any {
	if a == nil {
		return nil
	}
	b := map[string]any{}
	for k, v := range map[string]types.Int64{"min": a.Min, "max": a.Max, "cpu_up": a.CPUUp, "cpu_down": a.CPUDown, "mem_up": a.MemUp, "mem_down": a.MemDown, "window_s": a.WindowS, "cooldown_up_s": a.CooldownUpS, "cooldown_down_s": a.CooldownDownS} {
		if !v.IsNull() && !v.IsUnknown() {
			b[k] = v.ValueInt64()
		}
	}
	return b
}

// known is a planned value that is set (not null, not unknown).
func known(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }

// extraSpec adds the planned isolation, GPU and watch paths that differ from the prior state (st nil: a new service,
// whose defaults are standard, no GPU and no paths) to a PUT …/spec body. It answers whether a deploy-only field
// (isolation, gpu) changed.
func extraSpec(ctx context.Context, spec map[string]any, m, st *serviceModel) bool {
	deployOnly := false
	if known(m.Isolation) && ((st == nil && m.Isolation.ValueString() != "standard") || (st != nil && !m.Isolation.Equal(st.Isolation))) {
		spec["isolation"] = m.Isolation.ValueString()
		deployOnly = true
	}
	if (st == nil && m.GPU != nil) || (st != nil && !sameGPU(m.GPU, st.GPU)) {
		spec["gpu"] = gpuBody(ctx, m.GPU)
		deployOnly = true
	}
	if known(m.WatchPaths) && ((st == nil && len(m.WatchPaths.Elements()) > 0) || (st != nil && !m.WatchPaths.Equal(st.WatchPaths))) {
		var w []string
		m.WatchPaths.ElementsAs(ctx, &w, false)
		if w == nil {
			w = []string{}
		}
		spec["watch"] = w
	}
	// docs/scaling.md §12: the runtime options of an existing service (a new one sends them in its create body).
	if st != nil {
		for k, v := range runtimeSpec(ctx, m, st) {
			spec[k] = v
			deployOnly = true
		}
	}
	return deployOnly
}

// writeScaleAndBuild sends the planned builder and scale where they differ from the prior state (st nil: a new
// service, builder auto, one replica, no rule), and waits for the app.scale jobs a deployed service gets.
func (r *serviceResource) writeScaleAndBuild(ctx context.Context, m, st *serviceModel) error {
	p := client.Params{"env": m.Environment.ValueString(), "name": m.Name.ValueString()}
	build := map[string]any{}
	if known(m.Builder) && ((st == nil && m.Builder.ValueString() != "auto") || (st != nil && !m.Builder.Equal(st.Builder))) {
		build["builder"] = m.Builder.ValueString()
	}
	// docs/builds.md §13.1, §13.2: the build memory and build arguments, where the plan differs from the prior state.
	if known(m.BuildMemoryMB) && (st == nil || !m.BuildMemoryMB.Equal(st.BuildMemoryMB)) {
		build["memory_mb"] = m.BuildMemoryMB.ValueInt64()
	}
	if !m.BuildArgs.IsNull() && !m.BuildArgs.IsUnknown() && ((st == nil && len(m.BuildArgs.Elements()) > 0) || (st != nil && !m.BuildArgs.Equal(st.BuildArgs))) {
		args := map[string]string{}
		for k, v := range m.BuildArgs.Elements() {
			if s, ok := v.(types.String); ok {
				args[k] = s.ValueString()
			}
		}
		build["args"] = args
	}
	if len(build) > 0 {
		if _, err := r.c.Do(ctx, client.OpSetServiceBuilder, p, withOverride(build, overrides(m.OverrideFile)), nil); err != nil {
			return err
		}
	}
	scale := map[string]any{}
	if known(m.Replicas) && ((st == nil && m.Replicas.ValueInt64() != 1) || (st != nil && !m.Replicas.Equal(st.Replicas))) {
		scale["replicas"] = m.Replicas.ValueInt64()
	}
	if (st == nil && m.Autoscale != nil) || (st != nil && !sameAutoscale(m.Autoscale, st.Autoscale)) {
		scale["autoscale"] = autoscaleBody(m.Autoscale)
	}
	if len(scale) == 0 {
		return nil
	}
	var out serviceScaleAPI
	appr, err := r.c.Do(ctx, client.OpSetServiceScale, p, withOverride(scale, overrides(m.OverrideFile)), &out)
	if err != nil {
		return err
	}
	ids := out.Jobs
	if appr != nil {
		ids = appr.JobIDs()
	}
	return r.c.WaitJobs(ctx, ids)
}

// redeployFor applies a changed isolation profile or GPU request: an image service is deployed again with its image;
// a repository service gets a warning (the next build applies it).
func (r *serviceResource) redeployFor(ctx context.Context, m *serviceModel, diags *diag.Diagnostics) {
	if m.Repository != nil {
		diags.AddWarning("Applies at the next build", "The isolation profile or GPU request of "+m.Environment.ValueString()+"/"+m.Name.ValueString()+" is stored; the service's next deployment (a push or a deploy) runs with it.")
		return
	}
	if err := r.deploy(ctx, m, m.Image.ValueString()); err != nil {
		fail(diags, "Deploying the service with its new isolation profile or GPU request failed", err)
	}
}

// deploy deploys an image service's image and, with wait_for_deployment, waits for the deployment.
func (r *serviceResource) deploy(ctx context.Context, m *serviceModel, image string) error {
	var out struct {
		Deployment *deployment `json:"deployment"`
	}
	appr, err := r.c.Do(ctx, client.OpDeploy, client.Params{"env": m.Environment.ValueString(), "name": m.Name.ValueString()}, map[string]any{"image": image}, &out)
	if err != nil {
		return err
	}
	id := ""
	if out.Deployment != nil {
		id = out.Deployment.ID
	}
	if appr != nil {
		id = appr.DeploymentID
	}
	if m.WaitForDeployment.ValueBool() {
		_, err = waitDeployment(ctx, r.c, id)
	}
	return err
}

// writeExtras is a new service's P22 B fields (planned: the plan before any refresh): the spec extras, then the
// deployment that applies isolation or a GPU, then the builder and the scale. false when it failed (diags say why).
func (r *serviceResource) writeExtras(ctx context.Context, planned *serviceModel, st *serviceModel, diags *diag.Diagnostics) bool {
	spec := map[string]any{}
	deployOnly := extraSpec(ctx, spec, planned, st)
	if len(spec) > 0 {
		p := client.Params{"env": planned.Environment.ValueString(), "name": planned.Name.ValueString()}
		if _, err := r.c.Do(ctx, client.OpSetServiceSpec, p, withOverride(spec, overrides(planned.OverrideFile)), nil); err != nil {
			fail(diags, "Setting the service's isolation, GPU or watch paths failed", err)
			return false
		}
	}
	if deployOnly {
		r.redeployFor(ctx, planned, diags)
		if diags.HasError() {
			return false
		}
	}
	if err := r.writeScaleAndBuild(ctx, planned, st); err != nil {
		fail(diags, "Setting the service's builder, replicas or autoscale rule failed", err)
		return false
	}
	return true
}

// planReplicas: with an autoscale rule the API keeps the count inside [min, max]. A configured count outside the rule's
// range is refused at plan time; an unset one is planned as the API will store it (the prior count, clamped).
func planReplicas(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	var cfg types.Int64
	var rule *autoscaleModel
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("replicas"), &cfg)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("autoscale"), &rule)...)
	if resp.Diagnostics.HasError() || rule == nil || !known(rule.Min) || !known(rule.Max) {
		return
	}
	lo, hi := rule.Min.ValueInt64(), rule.Max.ValueInt64()
	if lo > hi {
		resp.Diagnostics.AddAttributeError(path.Root("autoscale").AtName("min"), "Invalid autoscale range", "min must not exceed max")
		return
	}
	if known(cfg) {
		if n := cfg.ValueInt64(); n < lo || n > hi {
			resp.Diagnostics.AddAttributeError(path.Root("replicas"), "Replicas outside the autoscale range", fmt.Sprintf("replicas = %d is outside autoscale's %d–%d: the platform keeps the count inside the range", n, lo, hi))
		}
		return
	}
	if cfg.IsUnknown() || req.State.Raw.IsNull() {
		return // a new service: the count is known after apply
	}
	var prior types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("replicas"), &prior)...)
	n := int64(1)
	if known(prior) {
		n = prior.ValueInt64()
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("replicas"), min(max(n, lo), hi))...)
}
