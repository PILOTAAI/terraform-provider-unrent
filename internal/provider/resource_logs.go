package provider

// P22 C (docs/terraform-v2.md §3.C): logs. unrent_log_drain ships the redacted logs of the services on some servers to
// a destination (Datadog, Loki, Better Stack, Axiom, New Relic, OTLP or a signed webhook): one policy job per server,
// which the provider waits for (an approver's passkey; one ceremony per run with §4). Its credential is write-only:
// sealed on this machine to each server it runs on (their public age recipients, from GET /log-drains), sent only as
// ciphertext, never in the plan, the state or a log. The platform keeps a drain as it was created (the console adds
// and removes drains), so every change replaces it: a new drain, then the old one removed (create_before_destroy
// avoids a gap). unrent_log_settings is one server's log retention: daily archives encrypted to the recovery kit in an
// off-site storage target of that server, a policy job in place. Reading archives, and testing a drain, are log reads
// and actions: they stay in the console (docs/terraform-v2.md §2).

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// The Org DO's rules (apps/control/src/logship-do.ts) and the policy.logdrain.set schema.
var (
	logDrainRe     = regexpMust(`^ld_[0-9a-f]{12}$`)
	logDrainURLRe  = regexpMust(`^https?://[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?(/[A-Za-z0-9._~-]+){0,8}/?$`)
	logDrainVendor = []string{"datadog", "loki", "betterstack", "axiom", "newrelic", "otlp", "webhook"}
	// The vendors with fixed hosts take a site; the others an endpoint URL. These need a credential.
	logDrainSites = map[string][]string{
		"datadog":  {"datadoghq.com", "us3.datadoghq.com", "us5.datadoghq.com", "datadoghq.eu", "ap1.datadoghq.com", "ap2.datadoghq.com", "uk1.datadoghq.com", "ddog-gov.com", "us2.ddog-gov.com"},
		"newrelic": {"us", "eu", "jp", "fedramp"},
		"axiom":    {"us-east-1", "eu-central-1"},
	}
	logDrainNeedsKey = map[string]bool{"datadog": true, "newrelic": true, "axiom": true, "betterstack": true, "webhook": true}
)

// logDrainAPI is a drain as GET /log-drains/{drain} answers it (the fields the provider reads).
type logDrainAPI struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Vendor string `json:"vendor"`
	Config struct {
		AllowPrivate bool   `json:"allow_private"`
		Site         string `json:"site"`
		URL          string `json:"url"`
		Dataset      string `json:"dataset"`
		Tenant       string `json:"tenant"`
		Username     string `json:"username"`
		Header       string `json:"header"`
	} `json:"config"`
	Envs    []string `json:"envs"`
	Target  string   `json:"target"`
	Servers []struct {
		AgentID string  `json:"agent_id"`
		State   string  `json:"state"`
		Error   *string `json:"error"`
	} `json:"servers"`
}

// logRetentionAPI is a server's retention in GET /log-retention/{agent} (null when off).
type logRetentionAPI struct {
	StorageID string  `json:"storage_id"`
	Days      int64   `json:"days"`
	State     string  `json:"state"`
	Error     *string `json:"error"`
}

// logServerAPI is a server in GET /log-drains (and GET /log-retention/{agent}).
type logServerAPI struct {
	AgentID              string           `json:"agent_id"`
	Recipient            *string          `json:"recipient"`
	RecipientAttestation json.RawMessage  `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	RecoveryKit          bool             `json:"recovery_kit"`
	Retention            *logRetentionAPI `json:"retention"`
}

// logDrainsAPI is GET /log-drains.
type logDrainsAPI struct {
	Drains  []logDrainAPI  `json:"drains"`
	Servers []logServerAPI `json:"servers"`
}

// ---------------------------------------------------------------- unrent_log_drain

type logDrainResource struct{ base }

func newLogDrainResource() resource.Resource { return &logDrainResource{} }

type logDrainModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Vendor       types.String `tfsdk:"vendor"`
	Site         types.String `tfsdk:"site"`
	URL          types.String `tfsdk:"url"`
	Dataset      types.String `tfsdk:"dataset"`
	Tenant       types.String `tfsdk:"tenant"`
	Username     types.String `tfsdk:"username"`
	Header       types.String `tfsdk:"header"`
	AllowPrivate types.Bool   `tfsdk:"allow_private"`
	Environments types.Set    `tfsdk:"environments"`
	ServerIDs    types.Set    `tfsdk:"server_ids"`
	KeyWO        types.String `tfsdk:"key_wo"`
	KeyVersion   types.String `tfsdk:"key_version"`
	Target       types.String `tfsdk:"target"`
	ServerStates types.Map    `tfsdk:"server_states"`
}

func (r *logDrainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_log_drain"
}

func (r *logDrainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	var sites []string
	for _, v := range logDrainSites {
		sites = append(sites, v...)
	}
	sort.Strings(sites)
	resp.Schema = schema.Schema{
		MarkdownDescription: "A log drain: the servers ship the redacted logs of their services (all, or those of `environments`) to Datadog, Grafana Loki, Better Stack, Axiom, New Relic, any OTLP/HTTP endpoint or a signed HTTPS webhook. " +
			"Creating it is one policy job per server, which waits for an approver's passkey (the provider prints the approval page). Needs an org admin. " +
			"The credential (`key_wo`) is write-only: sealed on this machine to each server, never in the plan or the state, never returned. " +
			"**Every change replaces the drain**: Unrent keeps a drain as it was created, so a new one is set (approved again) and the old one removed; add `lifecycle { create_before_destroy = true }` to keep shipping meanwhile. Bump `key_version` to send a new key." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, MarkdownDescription: "`ld_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.LengthBetween(1, 60), stringvalidator.RegexMatches(regexpMust(`^[^\x00-\x1f]*$`), "no control characters")}},
			"vendor": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "`" + strings.Join(logDrainVendor, "`, `") + "`.",
				Validators: []validator.String{stringvalidator.OneOf(logDrainVendor...)}},
			"site": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "Datadog site (`datadoghq.eu`, …), New Relic region (`us`, `eu`, `jp`, `fedramp`) or Axiom edge (`us-east-1`, `eu-central-1`); those vendors only.",
				Validators: []validator.String{stringvalidator.OneOf(sites...)}},
			"url": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "The endpoint of a `loki`, `betterstack`, `otlp` or `webhook` drain: https (plain http only with `allow_private`), without credentials, query or fragment.",
				Validators: []validator.String{stringvalidator.LengthAtMost(300), stringvalidator.RegexMatches(logDrainURLRe, "an http(s) URL without credentials, query or fragment")}},
			"dataset":  schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "Axiom: the dataset.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[a-zA-Z0-9._-]{1,128}$`), "letters, digits and . _ -")}},
			"tenant":   schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "Loki: the tenant (X-Scope-OrgID).", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9_.|-]{1,150}$`), "letters, digits and _ . | -")}},
			"username": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "Loki: the basic-auth user (`key_wo` is its password).", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9_.@-]{1,128}$`), "letters, digits and _ . @ -")}},
			"header":   schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "OTLP: the HTTP header that carries `key_wo` (default Authorization).", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z][A-Za-z0-9-]{0,63}$`), "an HTTP header name")}},
			"allow_private": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				MarkdownDescription: "The endpoint is on your own network (private, loopback or CGNAT addresses, and plain http). Link-local addresses are never allowed."},
			"environments": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
				PlanModifiers:       []planmodifier.Set{setplanmodifier.RequiresReplace()},
				MarkdownDescription: "Ship only these environments' logs (up to 16; needs admin in each of their projects). Empty: every environment.",
				Validators:          []validator.Set{setvalidator.SizeAtMost(16), setvalidator.ValueStringsAre(envValidator())}},
			"server_ids": schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType,
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown(), setplanmodifier.RequiresReplace()},
				MarkdownDescription: "The servers that ship to it (`agt_…`). Unset: every server of the organisation when it is created (a server enrolled later is not added).",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 64), setvalidator.ValueStringsAre(agentValidator())}},
			"key_wo": schema.StringAttribute{Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The API key, token, password, header value or webhook signing secret (write-only, Terraform/OpenTofu ≥ 1.11): sealed to each server, never stored. Required for datadog, newrelic, axiom, betterstack and webhook."},
			"key_version": schema.StringAttribute{Optional: true, PlanModifiers: replace, MarkdownDescription: "Change it to send a new `key_wo` (a new drain replaces this one)."},
			"target":      schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, MarkdownDescription: "`host:port` the servers ship to (the only address added to their egress allow-list)."},
			"server_states": schema.MapAttribute{Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Each server's state: `set` once it ships, `pending_approval`, `configuring`, `failed`, …"},
		},
	}
}

// ValidateConfig refuses at plan time what the API would refuse at apply: a site for a URL vendor or the reverse, a
// key missing where the vendor needs one, a vendor's own field on another vendor.
func (r *logDrainResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m logDrainModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Vendor.IsUnknown() || m.Vendor.IsNull() {
		return
	}
	v := m.Vendor.ValueString()
	set := func(s types.String) bool { return !s.IsNull() }
	if _, fixed := logDrainSites[v]; fixed {
		if !set(m.Site) && !m.Site.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("site"), "site is required", fmt.Sprintf("A %s drain takes a site: one of %s.", v, strings.Join(logDrainSites[v], ", ")))
		} else if known(m.Site) && !contains(logDrainSites[v], m.Site.ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("site"), "Not a site of this vendor", fmt.Sprintf("A %s drain takes one of %s.", v, strings.Join(logDrainSites[v], ", ")))
		}
		if set(m.URL) {
			resp.Diagnostics.AddAttributeError(path.Root("url"), "No URL for this vendor", fmt.Sprintf("A %s drain takes a site, not a URL.", v))
		}
		if known(m.AllowPrivate) && m.AllowPrivate.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root("allow_private"), "Not for this vendor", fmt.Sprintf("A %s drain ships to the vendor's own hosts.", v))
		}
	} else {
		if !set(m.URL) && !m.URL.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("url"), "url is required", fmt.Sprintf("A %s drain takes the endpoint's URL.", v))
		}
		if set(m.Site) {
			resp.Diagnostics.AddAttributeError(path.Root("site"), "No site for this vendor", fmt.Sprintf("A %s drain takes a URL, not a site.", v))
		}
	}
	only := map[string]struct {
		vendor string
		val    types.String
	}{"dataset": {"axiom", m.Dataset}, "tenant": {"loki", m.Tenant}, "username": {"loki", m.Username}, "header": {"otlp", m.Header}}
	for name, o := range only {
		if set(o.val) && v != o.vendor {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Not for this vendor", fmt.Sprintf("%s is for a %s drain only.", name, o.vendor))
		}
	}
	if v == "axiom" && !set(m.Dataset) && !m.Dataset.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("dataset"), "dataset is required", "An axiom drain names its dataset.")
	}
	if logDrainNeedsKey[v] && m.KeyWO.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("key_wo"), "key_wo is required", fmt.Sprintf("A %s drain needs its credential (sealed here to each server).", v))
	}
}

func (r *logDrainResource) set(ctx context.Context, m *logDrainModel, d *logDrainAPI) {
	opt := func(s string) types.String {
		if s == "" {
			return types.StringNull()
		}
		return types.StringValue(s)
	}
	m.ID = types.StringValue(d.ID)
	m.Name = types.StringValue(d.Name)
	m.Vendor = types.StringValue(d.Vendor)
	m.Site, m.URL, m.Dataset = opt(d.Config.Site), opt(d.Config.URL), opt(d.Config.Dataset)
	m.Tenant, m.Username, m.Header = opt(d.Config.Tenant), opt(d.Config.Username), opt(d.Config.Header)
	m.AllowPrivate = types.BoolValue(d.Config.AllowPrivate)
	envs := append([]string{}, d.Envs...)
	sort.Strings(envs)
	m.Environments = stringsToSet(envs)
	servers := []string{}
	states := map[string]string{}
	for _, s := range d.Servers {
		servers = append(servers, s.AgentID)
		states[s.AgentID] = s.State
	}
	sort.Strings(servers)
	m.ServerIDs = stringsToSet(servers)
	m.ServerStates, _ = types.MapValueFrom(ctx, types.StringType, states)
	m.Target = types.StringValue(d.Target)
	m.KeyWO = types.StringNull()
}

func (r *logDrainResource) get(ctx context.Context, id string) (*logDrainAPI, error) {
	var d logDrainAPI
	if err := r.c.Get(ctx, client.OpGetLogDrain, client.Params{"drain": id}, nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// body is the create request: the endpoint, scope and servers, and the key sealed to each of those servers once trust
// has checked every one's signature over its key (docs/agent-keys.md §8.1).
func (r *logDrainResource) body(ctx context.Context, m *logDrainModel, key string, trust *sealTrust) (map[string]any, error) {
	var view logDrainsAPI
	if err := r.c.Get(ctx, client.OpListLogDrains, nil, nil, &view); err != nil {
		return nil, err
	}
	recipients := map[string]string{}
	attestations := map[string]json.RawMessage{}
	for _, s := range view.Servers {
		if s.Recipient != nil {
			recipients[s.AgentID] = *s.Recipient
		} else {
			recipients[s.AgentID] = ""
		}
		attestations[s.AgentID] = s.RecipientAttestation
	}
	targets := stringSet(ctx, m.ServerIDs)
	if !known(m.ServerIDs) {
		for id := range recipients {
			targets = append(targets, id)
		}
		sort.Strings(targets)
	}
	if len(targets) == 0 {
		return nil, errorf("the organisation has no server to ship logs from yet: enrol one first")
	}
	b := map[string]any{"name": m.Name.ValueString(), "vendor": m.Vendor.ValueString(), "allow_private": m.AllowPrivate.ValueBool(), "servers": targets}
	for k, v := range map[string]types.String{"site": m.Site, "url": m.URL, "dataset": m.Dataset, "tenant": m.Tenant, "username": m.Username, "header": m.Header} {
		if known(v) {
			b[k] = v.ValueString()
		}
	}
	if envs := stringSet(ctx, m.Environments); len(envs) > 0 {
		b["envs"] = envs
	}
	if key != "" {
		var claims []recipientClaim
		for _, id := range targets {
			rcp, ok := recipients[id]
			if !ok {
				return nil, errorf("server %s is not a server of this organisation (is it enrolled?)", id)
			}
			if rcp == "" {
				return nil, errorf("server %s has no public key to seal the drain's key to yet", id)
			}
			claims = append(claims, recipientClaim{Agent: id, Recipient: rcp, Attestation: attestations[id]})
		}
		if err := trust.recipients(claims); err != nil {
			return nil, err
		}
		sealed := map[string]any{}
		for _, id := range targets {
			ct, err := client.Seal(recipients[id], key)
			if err != nil {
				return nil, err
			}
			sealed[id] = ct
		}
		b["sealed"] = sealed
	} else {
		for _, id := range targets {
			if _, ok := recipients[id]; !ok {
				return nil, errorf("server %s is not a server of this organisation (is it enrolled?)", id)
			}
		}
	}
	return b, nil
}

// logDrainSetDiags reports servers that did not set the drain (their error), after its jobs finished.
func logDrainSetDiags(d *logDrainAPI, diags *diag.Diagnostics) {
	for _, s := range d.Servers {
		if s.State == "set" {
			continue
		}
		msg := s.State
		if s.Error != nil && *s.Error != "" {
			msg += ": " + *s.Error
		}
		diags.AddError("The log drain was not set on every server", fmt.Sprintf("Server %s: %s. The drain %s exists and is tainted; the next apply replaces it.", s.AgentID, msg, d.ID))
	}
}

func (r *logDrainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m logDrainModel
	var key types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("key_wo"), &key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new drain has pinned nothing: each server's key is pinned on first use
	body, err := r.body(ctx, &m, str(key), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Sealing the log drain's key failed", err)
		return
	}
	var out struct {
		Drain struct {
			ID string `json:"id"`
		} `json:"drain"`
		Issued []string `json:"issued"`
	}
	appr, err := r.c.Do(ctx, client.OpCreateLogDrain, nil, body, &out)
	if err != nil && appr == nil {
		fail(&resp.Diagnostics, "Adding the log drain failed", err)
		return
	}
	// A held answer names the drain in its jobs' resource (logdrain/<id>).
	id, jobs := out.Drain.ID, out.Issued
	if appr != nil {
		id, jobs = strings.TrimPrefix(appr.Resource, "logdrain/"), appr.JobIDs()
	}
	if !logDrainRe.MatchString(id) {
		fail(&resp.Diagnostics, "Adding the log drain failed", errorf("the API answered without the drain's id (resource %q)", id))
		return
	}
	if err == nil {
		err = r.c.WaitJobs(ctx, jobs)
	}
	// Whatever exists is in the state (tainted on an error), so the next apply finds it instead of adding another.
	d, gerr := r.get(ctx, id)
	if gerr != nil {
		m.ID = types.StringValue(id)
		m.KeyWO = types.StringNull()
		m.Target = types.StringValue("")
		m.ServerStates = types.MapNull(types.StringType)
		if !known(m.ServerIDs) {
			m.ServerIDs = types.SetNull(types.StringType)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
		if err == nil {
			err = gerr
		}
		fail(&resp.Diagnostics, "The log drain was not set", err)
		return
	}
	r.set(ctx, &m, d)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err != nil {
		fail(&resp.Diagnostics, "The log drain was not set", err)
		return
	}
	logDrainSetDiags(d, &resp.Diagnostics)
}

func (r *logDrainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m logDrainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, err := r.get(ctx, m.ID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the log drain failed", err)
		return
	}
	r.set(ctx, &m, d)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update has nothing to send: every attribute but key_wo (write-only, sent only with a new drain) replaces the drain.
func (r *logDrainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st logDrainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.ServerStates = st.ServerStates
	m.KeyWO = types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *logDrainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m logDrainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		Issued []string `json:"issued"`
	}
	appr, err := r.c.Do(ctx, client.OpDeleteLogDrain, client.Params{"drain": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Removing the log drain failed", err)
		return
	}
	jobs := out.Issued
	if appr != nil {
		jobs = appr.JobIDs()
	}
	// The drain is already gone from the organisation; a server that is offline stops shipping when it reconnects.
	if err := r.c.WaitJobs(ctx, jobs); err != nil {
		resp.Diagnostics.AddWarning("The log drain is removed; a server has not confirmed yet", err.Error())
	}
}

func (r *logDrainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !logDrainRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected ld_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---------------------------------------------------------------- unrent_log_settings

type logSettingsResource struct{ base }

func newLogSettingsResource() resource.Resource { return &logSettingsResource{} }

type logSettingsModel struct {
	ID            types.String `tfsdk:"id"`
	ServerID      types.String `tfsdk:"server_id"`
	StorageID     types.String `tfsdk:"storage_id"`
	RetentionDays types.Int64  `tfsdk:"retention_days"`
	State         types.String `tfsdk:"state"`
}

func (r *logSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_log_settings"
}

func (r *logSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One server's log retention: its services' redacted logs kept as daily archives, encrypted to the organisation's recovery kit, in an off-site storage target of that server for `retention_days`. " +
			"The target must have passed its test and the server must hold the recovery kit's recipient (both set up in the console or with `unrent_storage_target`). " +
			"Every change is a policy job in place that waits for an approver's passkey. Needs an org admin. Destroy stops keeping logs; archives already in the bucket stay there. " +
			"Reading and downloading archives stay in the console (they are decrypted in the browser).",
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "The server id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()}},
			"storage_id": schema.StringAttribute{Required: true, MarkdownDescription: "An off-site `unrent_storage_target` of the server that passed its test (not `local`).",
				Validators: []validator.String{stringvalidator.RegexMatches(storageRe, "a storage target id"), stringvalidator.NoneOf("local")}},
			"retention_days": schema.Int64Attribute{Required: true, MarkdownDescription: "Days archives are kept (1–3650).", Validators: []validator.Int64{int64validator.Between(1, 3650)}},
			"state":          schema.StringAttribute{Computed: true, MarkdownDescription: "`set` once the server applied it."},
		},
	}
}

func (r *logSettingsResource) get(ctx context.Context, agent string) (*logServerAPI, error) {
	var s logServerAPI
	if err := r.c.Get(ctx, client.OpGetLogRetention, client.Params{"agent": agent}, nil, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *logSettingsResource) setModel(m *logSettingsModel, s *logServerAPI) {
	m.ID = types.StringValue(s.AgentID)
	m.ServerID = types.StringValue(s.AgentID)
	if s.Retention != nil {
		m.StorageID = types.StringValue(s.Retention.StorageID)
		m.RetentionDays = types.Int64Value(s.Retention.Days)
		m.State = types.StringValue(s.Retention.State)
	}
}

// apply sends the retention (a policy job: waits for its approval, then for the server) and reads it back.
func (r *logSettingsResource) apply(ctx context.Context, m *logSettingsModel, diags *diag.Diagnostics) {
	agent := m.ServerID.ValueString()
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpSetLogRetention, client.Params{"agent": agent}, map[string]any{"storage_id": m.StorageID.ValueString(), "days": m.RetentionDays.ValueInt64()}, &out)
	if err != nil && appr == nil {
		fail(diags, "Setting the log retention failed", err)
		return
	}
	jobs := []string{out.JobID}
	if appr != nil {
		jobs = appr.JobIDs()
	}
	if err == nil {
		err = r.c.WaitJobs(ctx, jobs)
	}
	if err != nil {
		fail(diags, "The log retention was not set", err)
		return
	}
	s, err := r.get(ctx, agent)
	if err != nil {
		fail(diags, "Reading the log retention failed", err)
		return
	}
	if s.Retention == nil || s.Retention.State != "set" {
		msg := "the server did not apply it"
		if s.Retention != nil && s.Retention.Error != nil && *s.Retention.Error != "" {
			msg = *s.Retention.Error
		}
		diags.AddError("The log retention was not set", fmt.Sprintf("Server %s: %s.", agent, msg))
		return
	}
	r.setModel(m, s)
}

func (r *logSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m logSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *logSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m logSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.get(ctx, m.ServerID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the log retention failed", err)
		return
	}
	// Off (or on its way off) in the console: planned again.
	if s.Retention == nil || s.Retention.State == "removing" {
		resp.State.RemoveResource(ctx)
		return
	}
	if s.Retention.State == "failed" {
		msg := "the server did not apply it"
		if s.Retention.Error != nil && *s.Retention.Error != "" {
			msg = *s.Retention.Error
		}
		resp.Diagnostics.AddWarning("The server's log retention failed", fmt.Sprintf("Server %s: %s. Change the configuration or apply it again from the console.", m.ServerID.ValueString(), msg))
	}
	r.setModel(&m, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *logSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m logSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *logSettingsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m logSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	appr, err := r.c.Do(ctx, client.OpDeleteLogRetention, client.Params{"agent": m.ServerID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Stopping the log retention failed", err)
		return
	}
	jobs := []string{out.JobID}
	if appr != nil {
		jobs = appr.JobIDs()
	}
	if err := r.c.WaitJobs(ctx, jobs); err != nil {
		fail(&resp.Diagnostics, "The server did not stop keeping logs", err)
	}
}

func (r *logSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !agentRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a server id (agt_…), got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
