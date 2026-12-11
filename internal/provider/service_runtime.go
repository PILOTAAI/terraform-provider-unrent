package provider

// docs/scaling.md §12: a service's runtime and deploy options on unrent_service: kind (web or worker: no port, no
// URL), strategy, singleton, stop_grace_s, shm_size_mb, the release command and secret files. They are spec fields
// (PUT …/spec, as isolation is), sent in the create body for a new service, and apply at the next deployment (not a
// config version): an image service is deployed again with its image when one changes.

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// serviceRuntimeAttributes are the runtime options of unrent_service.
func serviceRuntimeAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"kind": schema.StringAttribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "`web` (default: a port, a URL) or `worker`: a background process with no port and no URL (no default hostname, no domain), health-checked by staying up. A worker has no `port` and no `health_check_path`.",
			Validators:          []validator.String{stringvalidator.OneOf("web", "worker")},
		},
		"strategy": schema.StringAttribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Deploy order: `start_first` (default: the new copy is healthy before the old one stops) or `stop_first` (each old copy stops before its new one starts, one replica at a time).",
			Validators:          []validator.String{stringvalidator.OneOf("start_first", "stop_first")},
		},
		"singleton": schema.BoolAttribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			MarkdownDescription: "Exactly one copy, also during deploys: `stop_first`, one server, one replica, no autoscaling.",
		},
		"stop_grace_s": schema.Int64Attribute{
			Optional: true, MarkdownDescription: "Seconds between the stop signal and SIGKILL for every stop of the service's containers (1–600; unset: 10 s when a deploy replaces a copy, 30 s for stop and restart).",
			Validators: []validator.Int64{int64validator.Between(1, 600)},
		},
		"shm_size_mb": schema.Int64Attribute{
			Optional: true, MarkdownDescription: "The containers' `/dev/shm` in MiB (64–4096, at most `memory_mb`; unset: Docker's 64).",
			Validators: []validator.Int64{int64validator.Between(64, 4096)},
		},
		"release_command": schema.ListAttribute{
			ElementType: types.StringType, Optional: true,
			MarkdownDescription: "The release command: argv (no shell), run once per deploy in the new image with the service's variables, secrets, network and volumes, before any old copy is replaced. A non-zero exit fails the deploy and the current release keeps serving.",
			Validators:          []validator.List{listvalidator.SizeBetween(1, 32), listvalidator.ValueStringsAre(stringvalidator.LengthBetween(1, 512))},
		},
		"release_timeout_s": schema.Int64Attribute{
			Optional: true, Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			MarkdownDescription: "How long the release command may run (10–3600 s; unset: 900).",
			Validators:          []validator.Int64{int64validator.Between(10, 3600)},
		},
		"secret_files": schema.MapAttribute{
			ElementType: types.StringType, Optional: true,
			MarkdownDescription: "Secrets delivered as read-only files (mode 0400, the image's user) instead of in the environment: absolute path in the container → the name of one of the service's secrets (set with `unrent_service_variables`).",
			Validators: []validator.Map{mapvalidator.SizeAtMost(8), mapvalidator.KeysAre(stringvalidator.RegexMatches(regexpMust(`^/[A-Za-z0-9._@-]+(?:/[A-Za-z0-9._@-]+){0,15}$`), "an absolute path")),
				mapvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexpMust(`^[A-Z_][A-Z0-9_]{0,127}$`), "a secret's NAME"))},
		},
	}
}

// runtimeSpec is what the options of m change against st (nil: a new service, against the defaults), as spec fields.
func runtimeSpec(ctx context.Context, m, st *serviceModel) map[string]any {
	out := map[string]any{}
	strField := func(k string, v types.String, def string, prev *types.String) {
		if !known(v) {
			return
		}
		if (prev == nil && v.ValueString() != def) || (prev != nil && !v.Equal(*prev)) {
			out[k] = v.ValueString()
		}
	}
	var pk, ps *types.String
	var pb *types.Bool
	if st != nil {
		pk, ps, pb = &st.Kind, &st.Strategy, &st.Singleton
	}
	strField("kind", m.Kind, "web", pk)
	strField("strategy", m.Strategy, "start_first", ps)
	if known(m.Singleton) && ((pb == nil && m.Singleton.ValueBool()) || (pb != nil && !m.Singleton.Equal(*pb))) {
		out["singleton"] = m.Singleton.ValueBool()
	}
	intField := func(k string, v types.Int64, prev *types.Int64) {
		if v.IsUnknown() || (prev == nil && v.IsNull()) || (prev != nil && v.Equal(*prev)) {
			return
		}
		if v.IsNull() {
			out[k] = nil
		} else {
			out[k] = v.ValueInt64()
		}
	}
	var pg, pm *types.Int64
	if st != nil {
		pg, pm = &st.StopGraceS, &st.ShmSizeMB
	}
	intField("stop_grace_s", m.StopGraceS, pg)
	intField("shm_size_mb", m.ShmSizeMB, pm)
	if rel := releaseOf(ctx, m); st == nil && rel != nil || st != nil && !sameJSON(rel, releaseOf(ctx, st)) {
		out["release"] = rel
	}
	if files := secretFilesOf(ctx, m); st == nil && len(files) > 0 || st != nil && !sameJSON(files, secretFilesOf(ctx, st)) {
		out["secret_files"] = files
	}
	return out
}

// isRuntimeKey reports whether a spec field is one of the runtime options (not a config change).
func isRuntimeKey(k string) bool {
	switch k {
	case "kind", "strategy", "singleton", "stop_grace_s", "shm_size_mb", "release", "secret_files":
		return true
	}
	return false
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// releaseOf is the release command as the API takes it (nil: none).
func releaseOf(ctx context.Context, m *serviceModel) map[string]any {
	if !known(m.ReleaseCommand) || len(m.ReleaseCommand.Elements()) == 0 {
		return nil
	}
	var argv []string
	m.ReleaseCommand.ElementsAs(ctx, &argv, false)
	timeout := int64(900)
	if known(m.ReleaseTimeoutS) {
		timeout = m.ReleaseTimeoutS.ValueInt64()
	}
	return map[string]any{"argv": argv, "timeout_s": timeout}
}

// secretFilesOf is secret_files as the API takes it, sorted by path ([] for none).
func secretFilesOf(ctx context.Context, m *serviceModel) []map[string]string {
	out := []map[string]string{}
	if !known(m.SecretFiles) {
		return out
	}
	var files map[string]string
	m.SecretFiles.ElementsAs(ctx, &files, false)
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		out = append(out, map[string]string{"secret": files[p], "path": p})
	}
	return out
}

// readRuntime copies the options from a spec view into m (the defaults for a field an older control plane lacks).
func readRuntime(m *serviceModel, spec *serviceSpecAPI) {
	m.Kind, m.Strategy, m.Singleton = types.StringValue("web"), types.StringValue("start_first"), types.BoolValue(false)
	m.StopGraceS, m.ShmSizeMB, m.ReleaseTimeoutS = types.Int64Null(), types.Int64Null(), types.Int64Null()
	m.ReleaseCommand, m.SecretFiles = types.ListNull(types.StringType), types.MapNull(types.StringType)
	for _, f := range spec.Fields {
		switch f.Field {
		case "kind", "strategy":
			var s string
			if json.Unmarshal(f.Value, &s) == nil && s != "" {
				if f.Field == "kind" {
					m.Kind = types.StringValue(s)
				} else {
					m.Strategy = types.StringValue(s)
				}
			}
		case "singleton":
			var b bool
			if json.Unmarshal(f.Value, &b) == nil {
				m.Singleton = types.BoolValue(b)
			}
		case "stop_grace_s", "shm_size_mb":
			var n *int64
			if json.Unmarshal(f.Value, &n) == nil && n != nil {
				if f.Field == "stop_grace_s" {
					m.StopGraceS = types.Int64Value(*n)
				} else {
					m.ShmSizeMB = types.Int64Value(*n)
				}
			}
		case "release":
			var r *struct {
				Argv     []string `json:"argv"`
				TimeoutS int64    `json:"timeout_s"`
			}
			if json.Unmarshal(f.Value, &r) == nil && r != nil && len(r.Argv) > 0 {
				vals := make([]attr.Value, len(r.Argv))
				for i, a := range r.Argv {
					vals[i] = types.StringValue(a)
				}
				m.ReleaseCommand = types.ListValueMust(types.StringType, vals)
				m.ReleaseTimeoutS = types.Int64Value(r.TimeoutS)
			}
		case "secret_files":
			var files []struct{ Secret, Path string }
			if json.Unmarshal(f.Value, &files) == nil && len(files) > 0 {
				vals := map[string]attr.Value{}
				for _, x := range files {
					vals[x.Path] = types.StringValue(x.Secret)
				}
				m.SecretFiles = types.MapValueMust(types.StringType, vals)
			}
		}
	}
}

// serviceKindValidator: a web service has a port; a worker has none, and no HTTP health check path.
type serviceKindValidator struct{}

var _ resource.ConfigValidator = serviceKindValidator{}

func (serviceKindValidator) Description(context.Context) string {
	return "a web service has a port; a worker has no port and no health_check_path"
}

func (v serviceKindValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (serviceKindValidator) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var kind, hc types.String
	var port types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("kind"), &kind)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("port"), &port)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("health_check_path"), &hc)...)
	if resp.Diagnostics.HasError() || kind.IsUnknown() || port.IsUnknown() {
		return
	}
	if kind.ValueString() == "worker" {
		if !port.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("port"), "Invalid Attribute Combination", "a worker (kind = \"worker\") has no port")
		}
		if !hc.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("health_check_path"), "Invalid Attribute Combination", "a worker has no HTTP health check: it is checked by staying up")
		}
		return
	}
	if port.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("port"), "Missing Required Attribute", "a web service needs port (or set kind = \"worker\")")
	}
}
