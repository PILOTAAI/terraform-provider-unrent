package provider

// P22 C (docs/terraform-v2.md §3.C): an AI provider for Explain this failure and Ask AI (docs/ai-providers.md):
// Anthropic, an OpenAI-compatible endpoint, Bedrock or Vertex. Its key is write-only: sealed on this machine to each
// server (their public age recipients, from GET /ai), sent only as ciphertext with its last four characters, as the
// console does; never in the plan, the state or a log. Its endpoint is a policy job on every server (approver passkeys):
// the provider prints the approval page and waits, and never approves.

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	aiProviders   = []string{"anthropic", "openai_compatible", "bedrock", "vertex"}
	aiModelRe     = regexpMust(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)
	aiAnthropicRe = regexpMust(`^sk-ant-[A-Za-z0-9_-]{16,250}$`)
	aiOpenAIKeyRe = regexpMust(`^[A-Za-z0-9._~+/=:-]{4,512}$`)
	aiAWSKeyIDRe  = regexpMust(`^(AKIA|ASIA)[A-Z0-9]{16}$`)
	aiLast4Clean  = regexpMust(`[^A-Za-z0-9_-]`)
)

// aiSettingsAPI is GET /ai (the AiSettings component).
type aiSettingsAPI struct {
	Provider string `json:"provider"`
	Budget   struct {
		MonthlyTokens int64 `json:"monthly_tokens"`
		PerCallTokens int64 `json:"per_call_tokens"`
	} `json:"budget"`
	Providers []aiProviderAPI `json:"providers"`
	Servers   []struct {
		AgentID              string          `json:"agent_id"`
		Recipient            *string         `json:"recipient"`
		RecipientAttestation json.RawMessage `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	} `json:"servers"`
}

// keyClaims are the servers a key is sealed to (those with a public recipient), with their signed attestations.
func (s *aiSettingsAPI) keyClaims() []recipientClaim {
	var out []recipientClaim
	for _, sv := range s.Servers {
		if sv.Recipient != nil && *sv.Recipient != "" {
			out = append(out, recipientClaim{Agent: sv.AgentID, Recipient: *sv.Recipient, Attestation: sv.RecipientAttestation})
		}
	}
	return out
}

// aiProviderAPI is one provider of GET /ai (the AiProvider component).
type aiProviderAPI struct {
	ID     string `json:"id"`
	Active bool   `json:"active"`
	Models *struct {
		Extraction string `json:"extraction"`
		Diagnosis  string `json:"diagnosis"`
	} `json:"models"`
	Key *struct {
		Last4 string `json:"last4"`
	} `json:"key"`
	KeySealedTo []string `json:"key_sealed_to"`
	Endpoint    *struct {
		Host         string `json:"host"`
		BuiltIn      bool   `json:"built_in"`
		Flavor       string `json:"flavor"`
		BaseURL      string `json:"base_url"`
		Region       string `json:"region"`
		Project      string `json:"project"`
		AllowPrivate bool   `json:"allow_private"`
	} `json:"endpoint"`
	EndpointServers []struct {
		AgentID string `json:"agent_id"`
		State   string `json:"state"`
	} `json:"endpoint_servers"`
}

func aiSettings(ctx context.Context, c *client.Client) (*aiSettingsAPI, error) {
	var out aiSettingsAPI
	if err := c.Get(ctx, client.OpGetAiSettings, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *aiSettingsAPI) provider(id string) *aiProviderAPI {
	for i := range s.Providers {
		if s.Providers[i].ID == id {
			return &s.Providers[i]
		}
	}
	return nil
}

// serverIDs are the servers a key can be sealed to (those with a public recipient), sorted.
func (s *aiSettingsAPI) serverIDs() []string {
	var ids []string
	for _, sv := range s.Servers {
		if sv.Recipient != nil && *sv.Recipient != "" {
			ids = append(ids, sv.AgentID)
		}
	}
	sort.Strings(ids)
	return ids
}

// aiKeyLast4 checks a credential's shape for a provider and returns what may be shown of it, exactly as the console's
// credentialLast4 (apps/console/src/console/ai-api.ts) does. The value itself is only ever sealed.
func aiKeyLast4(p, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	switch p {
	case "anthropic":
		if !aiAnthropicRe.MatchString(v) {
			return "", errorf("that does not look like an Anthropic API key (it starts with sk-ant-)")
		}
		return v[len(v)-4:], nil
	case "openai_compatible":
		if !aiOpenAIKeyRe.MatchString(v) {
			return "", errorf("an API key is one line of letters, digits and ._~+/=:- (a self-hosted server without keys: any word, like \"ollama\")")
		}
		return aiLast4Clean.ReplaceAllString(v[len(v)-4:], "_"), nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(v), &j) != nil {
		if p == "bedrock" {
			return "", errorf(`the Bedrock credentials are JSON: {"access_key_id":"AKIA…","secret_access_key":"…"} or {"api_key":"…"}`)
		}
		return "", errorf("the Vertex credentials are the service account key file (JSON) from Google Cloud")
	}
	s := func(k string) string { x, _ := j[k].(string); return x }
	if p == "bedrock" {
		if aiAWSKeyIDRe.MatchString(s("access_key_id")) && s("secret_access_key") != "" {
			return s("access_key_id")[16:], nil
		}
		if k := s("api_key"); len(k) >= 20 {
			return aiLast4Clean.ReplaceAllString(k[len(k)-4:], "_"), nil
		}
		return "", errorf("Bedrock credentials need access_key_id and secret_access_key, or api_key")
	}
	if s("type") != "service_account" || len(s("private_key_id")) < 4 || s("private_key") == "" || s("client_email") == "" {
		return "", errorf(`that is not a service account key (type "service_account" with a private key)`)
	}
	id := s("private_key_id")
	return aiLast4Clean.ReplaceAllString(id[len(id)-4:], "_"), nil
}

// ---------------------------------------------------------------- unrent_ai_provider

type aiProviderResource struct{ base }

func newAiProviderResource() resource.Resource { return &aiProviderResource{} }

type aiEndpointModel struct {
	Flavor       types.String `tfsdk:"flavor"`
	BaseURL      types.String `tfsdk:"base_url"`
	Region       types.String `tfsdk:"region"`
	Project      types.String `tfsdk:"project"`
	AllowPrivate types.Bool   `tfsdk:"allow_private"`
}

var aiEndpointTypes = map[string]attr.Type{"flavor": types.StringType, "base_url": types.StringType, "region": types.StringType, "project": types.StringType, "allow_private": types.BoolType}

type aiProviderModel struct {
	ID              types.String `tfsdk:"id"`
	Provider        types.String `tfsdk:"provider_id"`
	Active          types.Bool   `tfsdk:"active"`
	ExtractionModel types.String `tfsdk:"extraction_model"`
	DiagnosisModel  types.String `tfsdk:"diagnosis_model"`
	Endpoint        types.Object `tfsdk:"endpoint"`
	KeyWO           types.String `tfsdk:"key_wo"`
	KeyVersion      types.String `tfsdk:"key_version"`
	KeyLast4        types.String `tfsdk:"key_last4"`
	KeySealedTo     types.List   `tfsdk:"key_sealed_to"`
	EndpointHost    types.String `tfsdk:"endpoint_host"`
	EndpointSetOn   types.List   `tfsdk:"endpoint_set_on"`
	Servers         types.List   `tfsdk:"servers"`
}

func (r *aiProviderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_provider"
}

func (r *aiProviderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An AI provider for Explain this failure and Ask AI (docs/ai-providers.md): `anthropic`, `openai_compatible`, `bedrock` or `vertex`, with its models, key and endpoint. One resource per provider. The key is write-only: sealed on this machine to every server, never in the plan or the state; only its last four characters are stored. The endpoint (not for Anthropic, whose is built in) is a policy job on every server: the provider prints the approval page and waits for approvers' passkeys. Needs an org admin. Destroy removes the key and the endpoint, and switches Ask AI back to Anthropic when this provider was the active one." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The provider.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"provider_id": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "`anthropic`, `openai_compatible`, `bedrock` or `vertex`.", Validators: []validator.String{stringvalidator.OneOf(aiProviders...)},
			},
			"active": schema.BoolAttribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "`true`: the provider Ask AI uses (set it on one provider only). `false` on a provider other than Anthropic: not used (when it was, Anthropic is again). Unset: not managed here (the state shows whether it is). Anthropic is what Ask AI uses when no other provider is active, so it takes no `false`.",
			},
			"extraction_model": schema.StringAttribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The model that extracts the evidence. Anthropic: one of the allow-listed models; others: your model id. Set with `diagnosis_model`; required to make a provider other than Anthropic active.",
				Validators:          []validator.String{stringvalidator.RegexMatches(aiModelRe, "a model id (letters, digits and . _ : / @ -)")},
			},
			"diagnosis_model": schema.StringAttribute{
				Optional: true, Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The model that writes the diagnosis (see `extraction_model`).",
				Validators:          []validator.String{stringvalidator.RegexMatches(aiModelRe, "a model id (letters, digits and . _ : / @ -)")},
			},
			"endpoint": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Where a provider other than Anthropic is reached. `openai_compatible`: `flavor` and `base_url` (`allow_private` for one on your own network, plain http allowed only then); `bedrock`: `region`; `vertex`: `region` and `project`. A policy job on every server (`policy.ai.endpoint.set`): a server sends nothing there until approvers sign it. Unset: the provider has no endpoint (one set in the console is removed).",
				Attributes: map[string]schema.Attribute{
					"flavor":        schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.OneOf("openai", "azure", "openrouter", "vllm", "ollama", "other")}},
					"base_url":      schema.StringAttribute{Optional: true, MarkdownDescription: "`http(s)://host[:port][/path]`, no trailing slash, no credentials.", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^https?://[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?(/[A-Za-z0-9._~-]+){0,6}$`), "http(s)://host[:port][/path] without a trailing slash, credentials, query or fragment")}},
					"region":        schema.StringAttribute{Optional: true, MarkdownDescription: "An AWS region (`eu-central-1`) or a Google Cloud location (`europe-west4`, `global`)."},
					"project":       schema.StringAttribute{Optional: true, MarkdownDescription: "The Google Cloud project id (Vertex)."},
					"allow_private": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), MarkdownDescription: "A self-hosted OpenAI-compatible server on your own network (private or loopback address, or plain http)."},
				},
			},
			"key_wo": schema.StringAttribute{
				Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The key (write-only, Terraform/OpenTofu ≥ 1.11): an Anthropic or OpenAI-compatible API key, or the JSON credentials of Bedrock (`access_key_id` and `secret_access_key`, or `api_key`) or Vertex (a service account key file). Sealed here to every server; a server enrolled later gets it at the next apply (the plan shows `key_sealed_to` changing). Unset: the key is not managed here.",
			},
			"key_version":     schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `key_wo`."},
			"key_last4":       schema.StringAttribute{Computed: true, MarkdownDescription: "The last four characters of the stored key (the console shows the same)."},
			"key_sealed_to":   schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The servers the key is sealed to (sorted)."},
			"endpoint_host":   schema.StringAttribute{Computed: true, MarkdownDescription: "The host evidence goes to."},
			"endpoint_set_on": schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The servers that hold the endpoint in their signed policy (sorted; every server for Anthropic)."},
			"servers":         schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Every server of the organisation (sorted)."},
		},
	}
}

func (r *aiProviderResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m aiProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Provider.IsUnknown() || m.Provider.IsNull() {
		return
	}
	p := m.Provider.ValueString()
	if p == "anthropic" && !m.Active.IsNull() && !m.Active.IsUnknown() && !m.Active.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("active"), "Anthropic cannot be switched off", "Ask AI uses Anthropic whenever no other provider is active: leave active unset here, and set active = true on the unrent_ai_provider you want instead.")
	}
	if m.ExtractionModel.IsNull() != m.DiagnosisModel.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("diagnosis_model"), "Set both models", "extraction_model and diagnosis_model are set together.")
	}
	if p != "anthropic" && !m.Active.IsNull() && m.Active.ValueBool() && (m.ExtractionModel.IsNull() || m.DiagnosisModel.IsNull()) {
		resp.Diagnostics.AddAttributeError(path.Root("extraction_model"), "Models are required", "A provider other than Anthropic needs extraction_model and diagnosis_model (your model ids) to be the active one.")
	}
	if !m.Endpoint.IsNull() && !m.Endpoint.IsUnknown() {
		var e aiEndpointModel
		resp.Diagnostics.Append(m.Endpoint.As(ctx, &e, objectAs)...)
		aiValidateEndpoint(p, &e, &resp.Diagnostics)
	}
	if !m.KeyWO.IsNull() && !m.KeyWO.IsUnknown() {
		if _, err := aiKeyLast4(p, m.KeyWO.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("key_wo"), "Not a "+p+" key", err.Error()+" (the value is not shown).")
		}
	}
}

// aiValidateEndpoint: which fields each provider takes (src/ai-providers.ts endpointParams checks them again).
func aiValidateEndpoint(p string, e *aiEndpointModel, diags *diag.Diagnostics) {
	at := path.Root("endpoint")
	has := func(v types.String) bool { return !v.IsNull() }
	switch p {
	case "anthropic":
		diags.AddAttributeError(at, "Anthropic has a built-in endpoint", "api.anthropic.com is built in: leave endpoint unset.")
	case "openai_compatible":
		if !has(e.Flavor) || !has(e.BaseURL) || has(e.Region) || has(e.Project) {
			diags.AddAttributeError(at, "An OpenAI-compatible endpoint takes flavor and base_url", "Set flavor and base_url only.")
		}
	case "bedrock":
		if !has(e.Region) || has(e.Flavor) || has(e.BaseURL) || has(e.Project) || e.AllowPrivate.ValueBool() {
			diags.AddAttributeError(at, "A Bedrock endpoint takes region", "Set region only (an AWS region like eu-central-1); Bedrock is never on a private network.")
		}
	case "vertex":
		if !has(e.Region) || !has(e.Project) || has(e.Flavor) || has(e.BaseURL) || e.AllowPrivate.ValueBool() {
			diags.AddAttributeError(at, "A Vertex endpoint takes region and project", "Set region (a Google Cloud location, or global) and project only.")
		}
	}
}

// set fills what the API reports. Active, the models and the endpoint follow the API; the write-only key never.
func (r *aiProviderResource) set(m *aiProviderModel, s *aiSettingsAPI, p *aiProviderAPI) {
	m.ID = types.StringValue(p.ID)
	m.Provider = types.StringValue(p.ID)
	m.Active = types.BoolValue(p.Active)
	if p.Models != nil {
		m.ExtractionModel, m.DiagnosisModel = types.StringValue(p.Models.Extraction), types.StringValue(p.Models.Diagnosis)
	} else {
		m.ExtractionModel, m.DiagnosisModel = types.StringNull(), types.StringNull()
	}
	m.KeyLast4 = types.StringNull()
	if p.Key != nil {
		m.KeyLast4 = types.StringValue(p.Key.Last4)
	}
	m.KeySealedTo = sortedList(p.KeySealedTo)
	m.Servers = sortedList(s.serverIDs())
	m.Endpoint = types.ObjectNull(aiEndpointTypes)
	m.EndpointHost = types.StringNull()
	if p.Endpoint != nil {
		m.EndpointHost = types.StringValue(p.Endpoint.Host)
		if !p.Endpoint.BuiltIn {
			opt := func(v string) types.String {
				if v == "" {
					return types.StringNull()
				}
				return types.StringValue(v)
			}
			m.Endpoint = types.ObjectValueMust(aiEndpointTypes, map[string]attr.Value{
				"flavor": opt(p.Endpoint.Flavor), "base_url": opt(p.Endpoint.BaseURL), "region": opt(p.Endpoint.Region), "project": opt(p.Endpoint.Project),
				"allow_private": types.BoolValue(p.Endpoint.AllowPrivate),
			})
		}
	}
	var setOn []string
	for _, e := range p.EndpointServers {
		if e.State == "set" || e.State == "built_in" {
			setOn = append(setOn, e.AgentID)
		}
	}
	m.EndpointSetOn = sortedList(setOn)
	m.KeyWO = types.StringNull()
}

func (r *aiProviderResource) read(ctx context.Context, m *aiProviderModel) (bool, error) {
	s, err := aiSettings(ctx, r.c)
	if err != nil {
		return false, err
	}
	p := s.provider(m.Provider.ValueString())
	if p == nil {
		return false, nil
	}
	r.set(m, s, p)
	return true, nil
}

// apply converges the provider to the plan: models, then the key (sealed to every server), then the endpoint (a policy
// job, waited for), then whether it is the active one. prior is the state before (nil on create). A key is sealed only
// to servers that signed their keys (docs/agent-keys.md §8.1): trust checks every one before anything is sent.
func (r *aiProviderResource) apply(ctx context.Context, plan *aiProviderModel, prior *aiProviderModel, key string, trust *sealTrust) error {
	p := plan.Provider.ValueString()
	ps := client.Params{"aiprovider": p}
	s, err := aiSettings(ctx, r.c)
	if err != nil {
		return err
	}
	cur := s.provider(p)
	if cur == nil {
		return errorf("the API does not know the AI provider %s", p)
	}
	resend := key != "" && (prior == nil || !plan.KeyVersion.Equal(prior.KeyVersion) || cur.Key == nil || !slices.Equal(cur.KeySealedTo, s.serverIDs()))
	if resend {
		if err := trust.recipients(s.keyClaims()); err != nil {
			return err
		}
	}
	if !plan.ExtractionModel.IsNull() && !plan.ExtractionModel.IsUnknown() && (prior == nil || !plan.ExtractionModel.Equal(prior.ExtractionModel) || !plan.DiagnosisModel.Equal(prior.DiagnosisModel)) {
		if _, err := r.c.Do(ctx, client.OpSetAiProviderModels, ps, map[string]any{"extraction_model": plan.ExtractionModel.ValueString(), "diagnosis_model": plan.DiagnosisModel.ValueString()}, nil); err != nil {
			return err
		}
	}
	if resend {
		if err := r.sealKey(ctx, s, p, key); err != nil {
			return err
		}
	}
	if !plan.Endpoint.IsNull() && !plan.Endpoint.IsUnknown() {
		var e aiEndpointModel
		if d := plan.Endpoint.As(ctx, &e, objectAs); d.HasError() {
			return errorf("endpoint: %v", d)
		}
		body := map[string]any{"allow_private": e.AllowPrivate.ValueBool()}
		for k, v := range map[string]types.String{"flavor": e.Flavor, "base_url": e.BaseURL, "region": e.Region, "project": e.Project} {
			if s := str(v); s != "" {
				body[k] = s
			}
		}
		var out struct {
			Jobs []client.JobRef `json:"jobs"`
		}
		appr, err := r.c.Do(ctx, client.OpSetAiEndpoint, ps, body, &out)
		if err != nil {
			return err
		}
		var ids []string
		if appr != nil {
			ids = appr.JobIDs()
		} else {
			for _, j := range out.Jobs {
				ids = append(ids, j.JobID)
			}
		}
		if err := r.c.WaitJobs(ctx, ids); err != nil {
			return err
		}
	} else if p != "anthropic" && cur.Endpoint != nil && !cur.Endpoint.BuiltIn {
		if _, err := r.c.Do(ctx, client.OpRemoveAiEndpoint, ps, nil, nil); err != nil && !client.IsNotFound(err) {
			return err
		}
	}
	if !plan.Active.IsNull() && !plan.Active.IsUnknown() {
		s, err := aiSettings(ctx, r.c)
		if err != nil {
			return err
		}
		switch want := plan.Active.ValueBool(); {
		case want && s.Provider != p:
			_, err = r.c.Do(ctx, client.OpSetAiActiveProvider, nil, map[string]any{"provider": p}, nil)
		case !want && s.Provider == p && p != "anthropic":
			_, err = r.c.Do(ctx, client.OpSetAiActiveProvider, nil, map[string]any{"provider": "anthropic"}, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// sealKey seals the key to every server of the organisation and replaces the stored one.
func (r *aiProviderResource) sealKey(ctx context.Context, s *aiSettingsAPI, p, key string) error {
	last4, err := aiKeyLast4(p, key)
	if err != nil {
		return err
	}
	sealed := map[string]any{}
	for _, sv := range s.Servers {
		if sv.Recipient == nil || *sv.Recipient == "" {
			continue
		}
		ct, err := client.Seal(*sv.Recipient, strings.TrimSpace(key))
		if err != nil {
			return err
		}
		sealed[sv.AgentID] = ct
	}
	if len(sealed) == 0 {
		return errorf("the organisation has no server to seal the key to yet: enrol one first")
	}
	_, err = r.c.Do(ctx, client.OpSetAiProviderKey, client.Params{"aiprovider": p}, map[string]any{"last4": last4, "sealed": sealed}, nil)
	return err
}

// finish reads the provider back after an apply; a configured active value is kept as planned (another provider's
// change in the same run may have moved it since: the next refresh shows the truth).
func (r *aiProviderResource) finish(ctx context.Context, plan *aiProviderModel, diags *diag.Diagnostics) {
	active, ver := plan.Active, plan.KeyVersion
	endpoint := plan.Endpoint
	found, err := r.read(ctx, plan)
	if err != nil {
		fail(diags, "Reading the AI provider failed", err)
		return
	}
	if !found {
		diags.AddError("The AI provider is gone", "The API no longer lists "+plan.Provider.ValueString())
		return
	}
	if !active.IsUnknown() {
		plan.Active = active
	}
	if !endpoint.IsNull() && !endpoint.IsUnknown() {
		plan.Endpoint = endpoint // as configured (the API answers the same fields)
	}
	plan.KeyVersion = ver
}

func (r *aiProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m aiProviderModel
	var key types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("key_wo"), &key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: each server's key is pinned on first use
	err := r.apply(ctx, &m, nil, str(key), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Configuring the AI provider failed", err)
		return
	}
	r.finish(ctx, &m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *aiProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m aiProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	found, err := r.read(ctx, &m)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the AI provider failed", err)
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *aiProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior aiProviderModel
	var key types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("key_wo"), &key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.apply(ctx, &m, &prior, str(key), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the AI provider failed", err)
		return
	}
	r.finish(ctx, &m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// ModifyPlan: a key configured here that is not sealed to every server (one enrolled since, or removed in the
// console), or an endpoint not held by every server, is sent again at the next apply.
func (r *aiProviderResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var key types.String
	var endpoint types.Object
	var sealed, setOn, servers types.List
	var last4 types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("key_wo"), &key)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("endpoint"), &endpoint)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("key_sealed_to"), &sealed)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("key_last4"), &last4)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("endpoint_set_on"), &setOn)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("servers"), &servers)...)
	if resp.Diagnostics.HasError() || servers.IsNull() || servers.IsUnknown() {
		return
	}
	resend := false
	if !key.IsNull() && (last4.IsNull() || !sealed.Equal(servers)) {
		resp.Diagnostics.AddWarning("The AI key is sealed again", "The key is not sealed to every server ("+strings.Join(elems(sealed), ", ")+" of "+strings.Join(elems(servers), ", ")+"): the apply seals key_wo to each of them.")
		resend = true
	}
	if !endpoint.IsNull() && !endpoint.IsUnknown() && !setOn.Equal(servers) {
		resp.Diagnostics.AddWarning("The AI endpoint is requested again", "Not every server holds the endpoint ("+strings.Join(elems(setOn), ", ")+" of "+strings.Join(elems(servers), ", ")+"): the apply asks the others, a policy job that waits for approvers' passkeys.")
		resend = true
	}
	if resend {
		for _, a := range []string{"key_sealed_to", "endpoint_set_on", "servers"} {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(a), types.ListUnknown(types.StringType))...)
		}
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("key_last4"), types.StringUnknown())...)
	}
}

func (r *aiProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m aiProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p := m.Provider.ValueString()
	ps := client.Params{"aiprovider": p}
	if _, err := r.c.Do(ctx, client.OpRemoveAiProviderKey, ps, nil, nil); err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the AI key failed", err)
		return
	}
	if p == "anthropic" {
		return
	}
	if !m.Endpoint.IsNull() {
		if _, err := r.c.Do(ctx, client.OpRemoveAiEndpoint, ps, nil, nil); err != nil && !client.IsNotFound(err) {
			fail(&resp.Diagnostics, "Removing the AI endpoint failed", err)
			return
		}
	}
	s, err := aiSettings(ctx, r.c)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the AI settings failed", err)
		return
	}
	if s.Provider == p {
		if _, err := r.c.Do(ctx, client.OpSetAiActiveProvider, nil, map[string]any{"provider": "anthropic"}, nil); err != nil {
			fail(&resp.Diagnostics, "Switching Ask AI back to Anthropic failed", err)
		}
	}
}

func (r *aiProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !slices.Contains(aiProviders, req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected one of "+strings.Join(aiProviders, ", ")+", got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("provider_id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
