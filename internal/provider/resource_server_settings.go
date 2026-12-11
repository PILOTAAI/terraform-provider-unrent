package provider

// P22 E (docs/terraform-v2.md §3.E): one server's settings, as the console's server page sets them: the capability
// ceiling, the isolation exceptions and the GPU switch, the Locked down profile with SSH from some networks or through
// Tailscale, hardening (a reviewed plan, then its apply), and TPM key protection. Every change is the console's own
// operation through /v1: a policy job (ceiling, isolation, Tailscale, key protection) is held for approver passkeys,
// and the provider prints the approval page and waits; it never approves. The Tailscale auth key is write-only: sealed
// here to the server, never in the plan or the state. Each block is optional: a block left out is not managed (the
// server keeps what it has), and destroying the resource changes nothing on the server.

import (
	"context"
	"encoding/json"
	"slices"
	"sort"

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
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// serverSettingsImportKey marks a state that was just imported: its first read fills every block the server reports.
const serverSettingsImportKey = "server_settings_import"

// serverSettingsRunAPI is a hardening run (the RUN schema of ServerSettings).
type serverSettingsRunAPI struct {
	ID         string  `json:"id"`
	Mode       string  `json:"mode"`
	State      string  `json:"state"`
	JobID      *string `json:"job_id"`
	PlanDigest *string `json:"plan_digest"`
	AllowPorts []int64 `json:"allow_ports"`
	Error      *string `json:"error"`
}

// serverSettingsAPI is getServerSettings' answer (the ServerSettings component).
type serverSettingsAPI struct {
	AgentID              string          `json:"agent_id"`
	Mode                 string          `json:"mode"`
	Recipient            *string         `json:"recipient"`
	RecipientAttestation json.RawMessage `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	Isolation            struct {
		Supported         bool `json:"supported"`
		PrivilegedBuilder bool `json:"privileged_builder"`
		AppCloudMetadata  bool `json:"app_cloud_metadata"`
		GPU               bool `json:"gpu"`
		GPUSupported      bool `json:"gpu_supported"`
	} `json:"isolation"`
	Exposure struct {
		Capable bool `json:"capable"`
		Profile *struct {
			Web     string   `json:"web"`
			SSH     string   `json:"ssh"`
			SSHFrom []string `json:"ssh_from"`
		} `json:"profile"`
		Tailscale *struct {
			JobID   string `json:"job_id"`
			Enabled bool   `json:"enabled"`
			State   string `json:"state"`
		} `json:"tailscale"`
	} `json:"exposure"`
	Hardening struct {
		Manageable bool                  `json:"manageable"`
		LastApply  *serverSettingsRunAPI `json:"last_apply"`
		Plan       *serverSettingsRunAPI `json:"plan"`
		Failing    []string              `json:"failing"`
	} `json:"hardening"`
	KeyProtection struct {
		Protection *string `json:"protection"`
		Binding    *string `json:"binding"`
		Pending    *struct {
			JobID string `json:"job_id"`
		} `json:"pending"`
	} `json:"key_protection"`
}

type serverSettingsIsolationModel struct {
	PrivilegedBuilder types.Bool `tfsdk:"privileged_builder"`
	AppCloudMetadata  types.Bool `tfsdk:"app_cloud_metadata"`
	GPU               types.Bool `tfsdk:"gpu"`
}

type serverSettingsExposureModel struct {
	Web     types.String `tfsdk:"web"`
	SSH     types.String `tfsdk:"ssh"`
	SSHFrom types.Set    `tfsdk:"ssh_from"`
}

type serverSettingsHardeningModel struct {
	AllowPorts types.Set `tfsdk:"allow_ports"`
}

type serverSettingsKeyProtectionModel struct {
	BootBinding types.String `tfsdk:"boot_binding"`
}

type serverSettingsModel struct {
	ID                      types.String                      `tfsdk:"id"`
	ServerID                types.String                      `tfsdk:"server_id"`
	Mode                    types.String                      `tfsdk:"mode"`
	Isolation               *serverSettingsIsolationModel     `tfsdk:"isolation"`
	Exposure                *serverSettingsExposureModel      `tfsdk:"exposure"`
	TailscaleAuthKeyWO      types.String                      `tfsdk:"tailscale_auth_key_wo"`
	TailscaleAuthKeyVersion types.String                      `tfsdk:"tailscale_auth_key_version"`
	Hardening               *serverSettingsHardeningModel     `tfsdk:"hardening"`
	KeyProtection           *serverSettingsKeyProtectionModel `tfsdk:"key_protection"`
}

type serverSettingsResource struct{ base }

func newServerSettingsResource() resource.Resource { return &serverSettingsResource{} }

func (r *serverSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_settings"
}

// serverSettingsModeRank orders the capability ceilings (only upward from here).
var serverSettingsModeRank = map[string]int{"observe": 0, "protect": 1, "manage": 2}

func (r *serverSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One server's settings, as its page in the console sets them: the capability ceiling, isolation exceptions and the GPU switch, the Locked down profile (web public or through a Cloudflare Tunnel only; SSH off, from some networks or through Tailscale only), hardening, and TPM key protection. **Raising the ceiling, the isolation exceptions, Tailscale and key protection are policy jobs**: the provider prints the approval page and waits for approvers' passkeys (verified by the agent itself); it never approves. The Tailscale auth key is write-only: sealed here to the server, never in the plan or the state. Hardening runs the reviewed-plan flow of the console: a check, then an apply of exactly that plan (bound to its digest); it runs again after an exposure change, since the host follows the profile through it. Each block is optional: a block left out is not managed, and destroying this resource changes nothing on the server. Needs an org admin. Agent self-updates are actions (`unrent server update`), not settings; when the platform rollout updates a server is `unrent_server_update_policy`." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()}},
			"mode": schema.StringAttribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The capability ceiling: `observe`, `protect` or `manage`. Raising it is a policy job (passkeys); lowering it is only possible on the server itself (`sudo unrent policy lower observe|protect`), so a lower value is refused at plan time.",
				Validators:          []validator.String{stringvalidator.OneOf("observe", "protect", "manage")},
			},
			"isolation": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "The server's isolation exceptions, signed together in one policy job (`policy.isolation.set`). The agent must report them (else update it first).",
				Attributes: map[string]schema.Attribute{
					"privileged_builder": schema.BoolAttribute{Required: true, MarkdownDescription: "Builds on this server run in a privileged builder (needed by some Dockerfiles; weakens isolation)."},
					"app_cloud_metadata": schema.BoolAttribute{Required: true, MarkdownDescription: "App containers may reach the cloud's metadata service (blocked by default)."},
					"gpu":                schema.BoolAttribute{Optional: true, MarkdownDescription: "GPU access for app containers (the GPU switch). Unset: kept as it is."},
				},
			},
			"exposure": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "The Locked down profile. The provider firewall of a server Unrent created follows at once; the host follows through hardening (set `hardening` too). `ssh = \"tailscale\"` joins the tailnet with `tailscale_auth_key_wo` (a policy job) and closes SSH everywhere else.",
				Attributes: map[string]schema.Attribute{
					"web": schema.StringAttribute{Required: true, MarkdownDescription: "`on_demand` (80/443 open only while a service needs them), `public` (80/443 always open) or `closed` (reached only through a Cloudflare Tunnel).", Validators: []validator.String{stringvalidator.OneOf("public", "on_demand", "closed")}},
					"ssh": schema.StringAttribute{Required: true, MarkdownDescription: "`off`, `from` (only from `ssh_from`) or `tailscale` (only through your tailnet).", Validators: []validator.String{stringvalidator.OneOf("off", "from", "tailscale")}},
					"ssh_from": schema.SetAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "With `ssh = \"from\"`: up to 10 IPv4 or IPv6 addresses or networks, in canonical form (e.g. `198.51.100.7/32`).",
						Validators: []validator.Set{setvalidator.SizeBetween(1, 10)}},
				},
			},
			"tailscale_auth_key_wo": schema.StringAttribute{
				Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "A Tailscale auth key (write-only, Terraform/OpenTofu ≥ 1.11), for `exposure.ssh = \"tailscale\"`: sealed here to the server, never stored. Sent when the server joins the tailnet or `tailscale_auth_key_version` changes.",
			},
			"tailscale_auth_key_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to join the tailnet again with a new `tailscale_auth_key_wo`."},
			"hardening": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Harden the host (firewall, SSH, unattended upgrades, Docker, swap, time, journald): a reviewed check, then the apply of that plan. Needs the server in manage mode. Read back from the last successful apply; checks that fail again on the server (drift) make the next plan apply it again.",
				Attributes: map[string]schema.Attribute{
					"allow_ports": schema.SetAttribute{Required: true, ElementType: types.Int64Type, MarkdownDescription: "Extra firewall ports to keep open besides 22, 80 and 443 (up to 32; `[]` for none).",
						Validators: []validator.Set{setvalidator.SizeAtMost(32)}},
				},
			},
			"key_protection": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Keep the server's identity keys in its TPM 2.0 (a policy job, `policy.keys.protect`). Keys never move back to software from here.",
				Attributes: map[string]schema.Attribute{
					"boot_binding": schema.StringAttribute{Required: true, MarkdownDescription: "`none`, or `pcr7` to seal them to the Secure Boot state too.", Validators: []validator.String{stringvalidator.OneOf("none", "pcr7")}},
				},
			},
		},
	}
}

func (r *serverSettingsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	// Each value is read on its own, and an unknown one (a module's variable while it is validated, or a value from
	// another resource) is checked again once it is known: reading the whole model would fail on an unknown block.
	var obj types.Object
	var key types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("exposure"), &obj)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tailscale_auth_key_wo"), &key)...)
	if resp.Diagnostics.HasError() || !known(obj) {
		return
	}
	var e serverSettingsExposureModel
	resp.Diagnostics.Append(obj.As(ctx, &e, basetypes.ObjectAsOptions{})...)
	if resp.Diagnostics.HasError() || e.SSH.IsUnknown() {
		return
	}
	ssh := e.SSH.ValueString()
	if ssh == "from" && e.SSHFrom.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("exposure").AtName("ssh_from"), "ssh_from is required", "ssh = \"from\" lets SSH in only from these networks: list at least one.")
	}
	if ssh != "from" && !e.SSHFrom.IsNull() && !e.SSHFrom.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("exposure").AtName("ssh_from"), "ssh_from is only for ssh = \"from\"", "Remove ssh_from, or set ssh = \"from\".")
	}
	if ssh != "tailscale" && !key.IsNull() && !key.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("tailscale_auth_key_wo"), "The auth key is for ssh = \"tailscale\"", "Set exposure.ssh = \"tailscale\" to join the tailnet, or remove tailscale_auth_key_wo.")
	}
}

// ModifyPlan refuses a lower ceiling: only the server itself can lower it.
func (r *serverSettingsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	// Only the mode is read: a planned block may still be unknown, which the whole model cannot hold.
	var planMode, stateMode types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("mode"), &planMode)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("mode"), &stateMode)...)
	if resp.Diagnostics.HasError() || !known(planMode) || stateMode.IsNull() {
		return
	}
	if serverSettingsModeRank[planMode.ValueString()] < serverSettingsModeRank[stateMode.ValueString()] {
		resp.Diagnostics.AddAttributeError(path.Root("mode"), "The ceiling cannot be lowered from here",
			"The server is in "+stateMode.ValueString()+" mode. Lowering it is only possible on the server itself: sudo unrent policy lower "+planMode.ValueString()+" (then restart unrentd and unrent-exec).")
	}
}

func (r *serverSettingsResource) view(ctx context.Context, agent string) (*serverSettingsAPI, error) {
	var v serverSettingsAPI
	if err := r.c.Get(ctx, client.OpGetServerSettings, client.Params{"agent": agent}, nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func serverSettingsSortedInts(s types.Set) []int64 {
	var out []int64
	for _, e := range s.Elements() {
		if v, ok := e.(types.Int64); ok {
			out = append(out, v.ValueInt64())
		}
	}
	slices.Sort(out)
	return out
}

func serverSettingsStrings(s types.Set) []string {
	var out []string
	for _, e := range s.Elements() {
		if v, ok := e.(types.String); ok {
			out = append(out, v.ValueString())
		}
	}
	sort.Strings(out)
	return out
}

func serverSettingsIntSet(list []int64) types.Set {
	elems := make([]attr.Value, 0, len(list))
	for _, p := range list {
		elems = append(elems, types.Int64Value(p))
	}
	s, _ := types.SetValue(types.Int64Type, elems)
	return s
}

func serverSettingsStringSet(list []string) types.Set {
	elems := make([]attr.Value, 0, len(list))
	for _, p := range list {
		elems = append(elems, types.StringValue(p))
	}
	s, _ := types.SetValue(types.StringType, elems)
	return s
}

// The blocks as the server reports them (nil: not set there).

func serverSettingsIsolationOf(v *serverSettingsAPI) *serverSettingsIsolationModel {
	if !v.Isolation.Supported {
		return nil
	}
	m := &serverSettingsIsolationModel{PrivilegedBuilder: types.BoolValue(v.Isolation.PrivilegedBuilder), AppCloudMetadata: types.BoolValue(v.Isolation.AppCloudMetadata), GPU: types.BoolNull()}
	if v.Isolation.GPUSupported {
		m.GPU = types.BoolValue(v.Isolation.GPU)
	}
	return m
}

func serverSettingsExposureOf(v *serverSettingsAPI) *serverSettingsExposureModel {
	p := v.Exposure.Profile
	if p == nil {
		return nil
	}
	m := &serverSettingsExposureModel{Web: types.StringValue(p.Web), SSH: types.StringValue(p.SSH), SSHFrom: types.SetNull(types.StringType)}
	if p.SSH == "from" && len(p.SSHFrom) > 0 {
		m.SSHFrom = serverSettingsStringSet(p.SSHFrom)
	}
	return m
}

func serverSettingsHardeningOf(v *serverSettingsAPI) *serverSettingsHardeningModel {
	a := v.Hardening.LastApply
	if a == nil || a.State != "succeeded" || len(v.Hardening.Failing) > 0 {
		return nil
	}
	return &serverSettingsHardeningModel{AllowPorts: serverSettingsIntSet(a.AllowPorts)}
}

func serverSettingsKeyProtectionOf(v *serverSettingsAPI) *serverSettingsKeyProtectionModel {
	k := v.KeyProtection
	if k.Protection == nil || *k.Protection != "tpm" {
		return nil
	}
	b := "none"
	if k.Binding != nil && *k.Binding != "" {
		b = *k.Binding
	}
	return &serverSettingsKeyProtectionModel{BootBinding: types.StringValue(b)}
}

// fill sets what the server reports: the ceiling always, each block the state manages (all of them after an import).
func (r *serverSettingsResource) fill(m *serverSettingsModel, v *serverSettingsAPI, all bool) {
	m.ID = types.StringValue(v.AgentID)
	m.ServerID = types.StringValue(v.AgentID)
	m.Mode = types.StringValue(v.Mode)
	if all || m.Isolation != nil {
		m.Isolation = serverSettingsIsolationOf(v)
	}
	if all || m.Exposure != nil {
		m.Exposure = serverSettingsExposureOf(v)
	}
	if all || m.Hardening != nil {
		m.Hardening = serverSettingsHardeningOf(v)
	}
	if all || m.KeyProtection != nil {
		m.KeyProtection = serverSettingsKeyProtectionOf(v)
	}
	m.TailscaleAuthKeyWO = types.StringNull()
}

// wait follows the jobs a change issued (the approval first when it was held).
func (r *serverSettingsResource) wait(ctx context.Context, appr *client.Approval, refs []client.JobRef, single string) error {
	ids := []string{}
	if appr != nil {
		ids = appr.JobIDs()
	} else {
		for _, j := range refs {
			ids = append(ids, j.JobID)
		}
		if single != "" {
			ids = append(ids, single)
		}
	}
	return r.c.WaitJobs(ctx, ids)
}

// converge makes the server match the plan, block by block, comparing with what the server reports (so nothing is
// issued for a value it already holds). prior is the state before (nil on create); key the write-only auth key. When
// the auth key is to be sealed, trust checks the server's signature over its key first, before anything is sent.
func (r *serverSettingsResource) converge(ctx context.Context, m *serverSettingsModel, prior *serverSettingsModel, key string, trust *sealTrust) error {
	agent := m.ServerID.ValueString()
	p := client.Params{"agent": agent}
	v, err := r.view(ctx, agent)
	if err != nil {
		return err
	}
	if want := m.Exposure; want != nil && key != "" && v.Recipient != nil && *v.Recipient != "" {
		curSSH := ""
		if cur := serverSettingsExposureOf(v); cur != nil {
			curSSH = cur.SSH.ValueString()
		}
		newKey := prior != nil && !prior.TailscaleAuthKeyVersion.Equal(m.TailscaleAuthKeyVersion)
		if want.SSH.ValueString() == "tailscale" && (curSSH != "tailscale" || newKey) {
			if err := trust.recipients([]recipientClaim{{Agent: agent, Recipient: *v.Recipient, Attestation: v.RecipientAttestation}}); err != nil {
				return err
			}
		}
	}
	var jobs struct {
		Jobs []client.JobRef `json:"jobs"`
	}
	// 1. The ceiling (hardening needs manage).
	if want := str(m.Mode); want != "" && want != v.Mode {
		if serverSettingsModeRank[want] < serverSettingsModeRank[v.Mode] {
			return errorf("server %s is in %s mode: lowering it to %s is only possible on the server (sudo unrent policy lower %s)", agent, v.Mode, want, want)
		}
		appr, err := r.c.Do(ctx, client.OpRaiseServerSettingsCeiling, p, map[string]any{"mode": want}, &jobs)
		if err != nil {
			return err
		}
		if err := r.wait(ctx, appr, jobs.Jobs, ""); err != nil {
			return err
		}
	}
	// 2. Isolation exceptions and the GPU switch, signed together.
	if want := m.Isolation; want != nil {
		cur := serverSettingsIsolationOf(v)
		gpuChanged := !want.GPU.IsNull() && (cur == nil || cur.GPU.ValueBool() != want.GPU.ValueBool())
		if cur == nil || cur.PrivilegedBuilder.ValueBool() != want.PrivilegedBuilder.ValueBool() || cur.AppCloudMetadata.ValueBool() != want.AppCloudMetadata.ValueBool() || gpuChanged {
			b := map[string]any{"privileged_builder": want.PrivilegedBuilder.ValueBool(), "app_cloud_metadata": want.AppCloudMetadata.ValueBool()}
			if !want.GPU.IsNull() {
				b["gpu"] = want.GPU.ValueBool()
			}
			appr, err := r.c.Do(ctx, client.OpSetServerSettingsIsolation, p, b, &jobs)
			if err != nil {
				return err
			}
			if err := r.wait(ctx, appr, jobs.Jobs, ""); err != nil {
				return err
			}
		}
	}
	// 3. Key protection.
	if want := m.KeyProtection; want != nil {
		cur := serverSettingsKeyProtectionOf(v)
		if cur == nil || cur.BootBinding.ValueString() != want.BootBinding.ValueString() {
			appr, err := r.c.Do(ctx, client.OpSetServerSettingsKeyProtection, p, map[string]any{"boot_binding": want.BootBinding.ValueString()}, &jobs)
			if err != nil {
				return err
			}
			if err := r.wait(ctx, appr, jobs.Jobs, ""); err != nil {
				return err
			}
		}
	}
	// 4. Exposure: Tailscale first (joining or leaving the tailnet is the policy job), then the profile.
	exposureChanged := false
	if want := m.Exposure; want != nil {
		cur := serverSettingsExposureOf(v)
		curSSH := ""
		if cur != nil {
			curSSH = cur.SSH.ValueString()
		}
		wantSSH := want.SSH.ValueString()
		newKey := prior != nil && !prior.TailscaleAuthKeyVersion.Equal(m.TailscaleAuthKeyVersion)
		var ts struct {
			JobID string `json:"job_id"`
		}
		switch {
		case wantSSH == "tailscale" && (curSSH != "tailscale" || newKey):
			if key == "" {
				return errorf("exposure.ssh = \"tailscale\" joins the tailnet with an auth key: set tailscale_auth_key_wo")
			}
			if v.Recipient == nil || *v.Recipient == "" {
				return errorf("server %s has no public key yet (is it enrolled?): the auth key cannot be sealed to it", agent)
			}
			ct, err := client.Seal(*v.Recipient, key)
			if err != nil {
				return err
			}
			appr, err := r.c.Do(ctx, client.OpSetServerSettingsTailscale, p, map[string]any{"enabled": true, "auth_key": ct}, &ts)
			if err != nil {
				return err
			}
			if err := r.wait(ctx, appr, nil, ts.JobID); err != nil {
				return err
			}
			exposureChanged = true
		case wantSSH != "tailscale" && curSSH == "tailscale":
			appr, err := r.c.Do(ctx, client.OpSetServerSettingsTailscale, p, map[string]any{"enabled": false}, &ts)
			if err != nil {
				return err
			}
			if err := r.wait(ctx, appr, nil, ts.JobID); err != nil {
				return err
			}
			exposureChanged = true
		}
		if exposureChanged {
			if v, err = r.view(ctx, agent); err != nil {
				return err
			}
			cur = serverSettingsExposureOf(v)
		}
		if cur == nil || cur.Web.ValueString() != want.Web.ValueString() || cur.SSH.ValueString() != wantSSH || !slices.Equal(serverSettingsStrings(cur.SSHFrom), serverSettingsStrings(want.SSHFrom)) {
			b := map[string]any{"web": want.Web.ValueString(), "ssh": wantSSH}
			if wantSSH == "from" {
				b["ssh_from"] = serverSettingsStrings(want.SSHFrom)
			}
			if _, err := r.c.Do(ctx, client.OpSetServerSettingsExposure, p, b, nil); err != nil {
				return err
			}
			exposureChanged = true
		}
	}
	// 5. Hardening: the reviewed-plan flow (a check, then the apply of that plan by its digest), also after an exposure
	// change, since the host's firewall follows the profile through it.
	if want := m.Hardening; want != nil {
		cur := serverSettingsHardeningOf(v)
		ports := serverSettingsSortedInts(want.AllowPorts)
		if cur == nil || exposureChanged || !slices.Equal(serverSettingsSortedInts(cur.AllowPorts), ports) {
			if err := r.harden(ctx, p, ports); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *serverSettingsResource) harden(ctx context.Context, p client.Params, ports []int64) error {
	var run struct {
		Run serverSettingsRunAPI `json:"run"`
	}
	if ports == nil {
		ports = []int64{}
	}
	if _, err := r.c.Do(ctx, client.OpCheckServerSettingsHardening, p, map[string]any{"allow_ports": ports}, &run); err != nil {
		return err
	}
	if run.Run.JobID != nil {
		if err := r.c.WaitJobs(ctx, []string{*run.Run.JobID}); err != nil {
			return err
		}
	}
	v, err := r.view(ctx, p["agent"])
	if err != nil {
		return err
	}
	plan := v.Hardening.Plan
	if plan == nil || plan.ID != run.Run.ID || plan.State != "succeeded" || plan.PlanDigest == nil {
		return errorf("the hardening check of server %s did not produce a plan to apply", p["agent"])
	}
	if _, err := r.c.Do(ctx, client.OpApplyServerSettingsHardening, p, map[string]any{"plan_digest": *plan.PlanDigest}, &run); err != nil {
		return err
	}
	if run.Run.JobID != nil {
		return r.c.WaitJobs(ctx, []string{*run.Run.JobID})
	}
	return nil
}

func (r *serverSettingsResource) apply(ctx context.Context, m *serverSettingsModel, prior *serverSettingsModel, key string, trust *sealTrust) error {
	if err := r.converge(ctx, m, prior, key, trust); err != nil {
		return err
	}
	v, err := r.view(ctx, m.ServerID.ValueString())
	if err != nil {
		return err
	}
	// The managed blocks now hold the planned values (each one converged above); the next refresh reads them back.
	m.ID = types.StringValue(v.AgentID)
	m.Mode = types.StringValue(v.Mode)
	m.TailscaleAuthKeyWO = types.StringNull()
	return nil
}

func (r *serverSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serverSettingsModel
	var key types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tailscale_auth_key_wo"), &key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: the server's key is pinned on first use
	err := r.apply(ctx, &m, nil, str(key), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Setting the server's settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serverSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior serverSettingsModel
	var key types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tailscale_auth_key_wo"), &key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.apply(ctx, &m, &prior, str(key), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the server's settings failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *serverSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serverSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	imported, d := req.Private.GetKey(ctx, serverSettingsImportKey)
	resp.Diagnostics.Append(d...)
	v, err := r.view(ctx, m.ServerID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the server's settings failed", err)
		return
	}
	gpuUnmanaged := m.Isolation != nil && m.Isolation.GPU.IsNull()
	r.fill(&m, v, len(imported) > 0)
	if gpuUnmanaged && m.Isolation != nil {
		m.Isolation.GPU = types.BoolNull()
	}
	if len(imported) > 0 {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, serverSettingsImportKey, nil)...)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete changes nothing on the server: its settings stay as they are (lowering the ceiling and moving keys out of
// the TPM are not possible from here, and loosening a setting on destroy would be a surprise).
func (r *serverSettingsResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *serverSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 1, "<server_id>", &resp.Diagnostics)
	if p == nil {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[0])...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, serverSettingsImportKey, []byte(`true`))...)
}
