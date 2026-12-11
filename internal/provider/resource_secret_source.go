package provider

// P22 C (docs/terraform-v2.md §3.C): unrent_secret_source — one of the organisation's secret managers (Vault/OpenBao,
// Infisical, Doppler, AWS Secrets Manager and Parameter Store, Google Secret Manager, Azure Key Vault, 1Password
// Connect, Bitwarden Secrets Manager), as Settings → Secret managers sets it. The credential is write-only: built here
// as the JSON the agent expects (the console's credentialJSON) and sealed on this machine to each server in the
// source's scope (their public age recipients, from GET /secret-sources), sent only as ciphertext, never in the plan,
// the state or a log. Every change is a policy job per server held for approver passkeys: the provider prints the
// approval page and waits, and never approves. Variables reference a source with `ref+<name>://…` (unrent_variables,
// unrent_service_variables `references`).

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	// apps/control/src/secret-refs.ts SOURCE_NAME and PROVIDERS.
	secretSourceNameRe   = regexp.MustCompile(`^([a-z][a-z0-9]{1,15})(?:-([a-z0-9]{1,20}))?$`)
	secretSourceProvider = []string{"vault", "infisical", "doppler", "awssm", "awsps", "gcpsm", "azurekv", "onepassword", "bitwarden"}
	secretSourceBitwRe   = regexp.MustCompile(`^0\.([0-9a-fA-F-]{36})\.[A-Za-z0-9]+:[A-Za-z0-9+/=]+$`)
	secretSourceHintRe   = regexp.MustCompile(`[^A-Za-z0-9._-]`)
)

// secretSourceAPI is the API's SecretSource (the fields the provider reads).
type secretSourceAPI struct {
	Name         string            `json:"name"`
	Provider     string            `json:"provider"`
	Host         string            `json:"host"`
	Config       secretSourceCfg   `json:"config"`
	Environments []string          `json:"environments"`
	Keyless      bool              `json:"keyless"`
	Servers      []secretSourceSrv `json:"servers"`
	UsedBy       []string          `json:"used_by"`
}

type secretSourceCfg struct {
	Address      *string `json:"address"`
	AllowPrivate bool    `json:"allow_private"`
	CaPem        *string `json:"ca_pem"`
	AuthMethod   *string `json:"auth_method"`
	Mount        *string `json:"mount"`
	Role         *string `json:"role"`
	Namespace    *string `json:"namespace"`
	Project      *string `json:"project"`
	Region       *string `json:"region"`
	VaultName    *string `json:"vault_name"`
	Tenant       *string `json:"tenant"`
}

type secretSourceSrv struct {
	AgentID       string `json:"agent_id"`
	State         string `json:"state"`
	HasCredential bool   `json:"has_credential"`
	InScope       bool   `json:"in_scope"`
}

// secretSourcesAPI is GET /secret-sources: the sources and each live server's recipient and environments.
type secretSourcesAPI struct {
	Sources []secretSourceAPI `json:"sources"`
	Servers []struct {
		AgentID              string          `json:"agent_id"`
		Recipient            *string         `json:"recipient"`
		RecipientAttestation json.RawMessage `json:"recipient_attestation"` // docs/agent-keys.md §8.1
		Environments         []string        `json:"environments"`
	} `json:"servers"`
}

type secretSourceResource struct{ base }

func newSecretSourceResource() resource.Resource { return &secretSourceResource{} }

type secretSourceModel struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	SecretProvider    types.String `tfsdk:"secret_provider"`
	Address           types.String `tfsdk:"address"`
	AllowPrivate      types.Bool   `tfsdk:"allow_private"`
	CaPem             types.String `tfsdk:"ca_pem"`
	AuthMethod        types.String `tfsdk:"auth_method"`
	Mount             types.String `tfsdk:"mount"`
	Role              types.String `tfsdk:"role"`
	Namespace         types.String `tfsdk:"namespace"`
	Project           types.String `tfsdk:"project"`
	Region            types.String `tfsdk:"region"`
	VaultName         types.String `tfsdk:"vault_name"`
	Tenant            types.String `tfsdk:"tenant"`
	Environments      types.Set    `tfsdk:"environments"`
	CredentialWO      types.Map    `tfsdk:"credential_wo"`
	CredentialVersion types.String `tfsdk:"credential_version"`
	Host              types.String `tfsdk:"host"`
	Keyless           types.Bool   `tfsdk:"keyless"`
	ServerStates      types.Map    `tfsdk:"server_states"`
	UsedBy            types.List   `tfsdk:"used_by"`
}

func (r *secretSourceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_secret_source"
}

func (r *secretSourceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	opt := func(desc string, v ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, MarkdownDescription: desc, Validators: v}
	}
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A secret manager services fetch secrets from at start (`ref+<name>://<path>[#<key>]` in `unrent_service_variables.references` or `unrent_variables.references`; the value never reaches Unrent's control plane). The credential is write-only: sealed on this machine to each server in the source's scope, never in the plan or the state, never returned. Every change is a policy job on each server: the provider prints the approval page and waits for approvers' passkeys (one per run with change sets). Needs an org admin. Destroying it is refused while a variable references it." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The name.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required: true, PlanModifiers: replace,
				MarkdownDescription: "The provider id, optionally `-<label>` (`vault`, `vault-eu`): what references name after `ref+`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(secretSourceNameRe, "the provider id, optionally -<label> (like vault or vault-eu)")},
			},
			"secret_provider": schema.StringAttribute{
				Required: true, PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf(secretSourceProvider...)},
				MarkdownDescription: "`vault` (HashiCorp Vault or OpenBao), `infisical`, `doppler`, `awssm` (AWS Secrets Manager), `awsps` (AWS Parameter Store), `gcpsm` (Google Secret Manager), `azurekv` (Azure Key Vault), `onepassword` (1Password Connect) or `bitwarden`. A source keeps its provider (a change replaces it).",
			},
			"address": opt("Self-hosted managers (vault, infisical, onepassword; bitwarden on your own server): `https://host[:port][/path]`."),
			"allow_private": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "The manager is on your own network (a private or loopback address; plain http allowed). Self-hosted managers only.",
			},
			"ca_pem":      opt("PEM CA certificates the servers trust for a self-hosted manager."),
			"auth_method": opt("Vault: `token`, `approle` or `jwt` (server-key sign-in: each server signs its own tokens and no credential is stored).", stringvalidator.OneOf("token", "approle", "jwt")),
			"mount":       opt("Vault approle or jwt: the auth mount path (default `approle` or `jwt`)."),
			"role":        opt("Vault jwt: the role the servers sign in with."),
			"namespace":   opt("Vault Enterprise or OpenBao namespace, like `team/a`."),
			"project":     opt("Infisical or Google Secret Manager: the project id."),
			"region":      opt("AWS: the region (`eu-central-1`); Bitwarden's cloud: `us` or `eu`."),
			"vault_name":  opt("Azure Key Vault: the vault name."),
			"tenant":      opt("Azure Key Vault: the directory (tenant) id or domain of the app registration."),
			"environments": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "The environments it serves (unset: every environment). The credential is sealed only to their servers, and the servers refuse references from other environments.",
				Validators:          []validator.Set{setvalidator.SizeBetween(1, 32), setvalidator.ValueStringsAre(envValidator())},
			},
			"credential_wo": schema.MapAttribute{
				Optional: true, WriteOnly: true, Sensitive: true, ElementType: types.StringType,
				MarkdownDescription: "The manager credential (write-only, Terraform/OpenTofu ≥ 1.11), by field: vault `token`, or `role_id` and `secret_id` (approle; none for jwt); infisical and azurekv `client_id` and `client_secret`; doppler and onepassword `token`; awssm and awsps `access_key_id`, `secret_access_key` and optionally `session_token`; gcpsm `service_account` (the key JSON); bitwarden `access_token`. Sent on create and when `credential_version`, `environments` or `auth_method` change.",
				Validators:          []validator.Map{mapvalidator.SizeAtMost(3)},
			},
			"credential_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send `credential_wo` again. A server in scope that does not hold the source (enrolled since, or its job failed or expired) shows as a change here."},
			"host":               schema.StringAttribute{Computed: true, MarkdownDescription: "The API host the servers reach (added to their egress allow-list once approved)."},
			"keyless":            schema.BoolAttribute{Computed: true, MarkdownDescription: "Vault server-key sign-in: no credential is stored."},
			"server_states":      schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "By server id (`agt_…`): `set`, `pending_approval`, `configuring`, `failed`, `expired`, `not_set`, …"},
			"used_by":            schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The services (`<environment>/<service>`) and layer variables that reference it."},
		},
	}
}

// secretSourceFields are the credential fields per provider and Vault sign-in method (the console's credentialFields):
// name → optional.
func secretSourceFields(provider, auth string) map[string]bool {
	switch provider {
	case "vault":
		switch auth {
		case "jwt":
			return map[string]bool{}
		case "approle":
			return map[string]bool{"role_id": false, "secret_id": false}
		}
		return map[string]bool{"token": false}
	case "infisical", "azurekv":
		return map[string]bool{"client_id": false, "client_secret": false}
	case "doppler", "onepassword":
		return map[string]bool{"token": false}
	case "awssm", "awsps":
		return map[string]bool{"access_key_id": false, "secret_access_key": false, "session_token": true}
	case "gcpsm":
		return map[string]bool{"service_account": false}
	case "bitwarden":
		return map[string]bool{"access_token": false}
	}
	return nil
}

func secretSourceKeyless(provider, auth string) bool { return provider == "vault" && auth == "jwt" }

// secretSourceCredential is the credential JSON the agent expects and a hint made only of a non-secret identifier
// (stricter than the console, which may show a token's last characters), or why the fields are not right.
func secretSourceCredential(provider, auth string, v map[string]string) (string, string, error) {
	fields := secretSourceFields(provider, auth)
	if len(fields) == 0 {
		return "", "", errorf("server-key sign-in (auth_method = \"jwt\") takes no credential_wo")
	}
	out := map[string]string{}
	for k, x := range v {
		if _, ok := fields[k]; !ok {
			names := make([]string, 0, len(fields))
			for n := range fields {
				names = append(names, n)
			}
			sort.Strings(names)
			return "", "", errorf("credential_wo: %s has no field %q (its fields: %s)", provider, k, strings.Join(names, ", "))
		}
		if x = strings.TrimSpace(x); x != "" {
			out[k] = x
		}
	}
	for k, optional := range fields {
		if _, ok := out[k]; !ok && !optional {
			return "", "", errorf("credential_wo: %s needs %s", provider, k)
		}
	}
	last4 := func(s string) string {
		s = secretSourceHintRe.ReplaceAllString(s, "")
		if len(s) > 4 {
			s = s[len(s)-4:]
		}
		return s
	}
	switch provider {
	case "gcpsm":
		var sa map[string]any
		if json.Unmarshal([]byte(out["service_account"]), &sa) != nil {
			return "", "", errorf("credential_wo.service_account is not JSON (the service account key file)")
		}
		if sa["type"] != "service_account" || sa["client_email"] == nil || sa["private_key"] == nil {
			return "", "", errorf("credential_wo.service_account is not a service account key (type service_account)")
		}
		b, _ := json.Marshal(sa)
		id, _ := sa["private_key_id"].(string)
		return string(b), last4(id), nil
	case "bitwarden":
		m := secretSourceBitwRe.FindStringSubmatch(out["access_token"])
		if m == nil {
			return "", "", errorf("credential_wo.access_token: a Bitwarden access token looks like 0.<id>.<secret>:<key>")
		}
		b, _ := json.Marshal(out)
		return string(b), last4(m[1]), nil
	}
	b, _ := json.Marshal(out)
	hint := ""
	for _, id := range []string{"role_id", "client_id", "access_key_id"} {
		if out[id] != "" {
			hint = last4(out[id])
		}
	}
	return string(b), hint, nil
}

func (r *secretSourceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m secretSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Name.IsUnknown() || m.SecretProvider.IsUnknown() || m.AuthMethod.IsUnknown() {
		return
	}
	p := m.SecretProvider.ValueString()
	if mm := secretSourceNameRe.FindStringSubmatch(m.Name.ValueString()); mm != nil && mm[1] != p {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Name does not match the provider", "the name is the provider id, optionally with -<label> (like "+p+" or "+p+"-eu)")
	}
	auth := m.AuthMethod.ValueString()
	if p == "vault" && m.AuthMethod.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("auth_method"), "auth_method required", "a Vault source signs in with token, approle or jwt")
	}
	if p != "vault" && !m.AuthMethod.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("auth_method"), "auth_method is Vault's", "only a Vault source has a sign-in method")
	}
	if m.CredentialWO.IsUnknown() {
		return
	}
	if m.CredentialWO.IsNull() {
		if !secretSourceKeyless(p, auth) {
			resp.Diagnostics.AddAttributeError(path.Root("credential_wo"), "credential_wo required", p+" needs its credential, sealed to your servers")
		}
		return
	}
	v := map[string]types.String{}
	resp.Diagnostics.Append(m.CredentialWO.ElementsAs(ctx, &v, false)...)
	plain := map[string]string{}
	for k, x := range v {
		if x.IsUnknown() {
			return
		}
		plain[k] = x.ValueString()
	}
	if _, _, err := secretSourceCredential(p, auth, plain); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("credential_wo"), "Invalid credential", err.Error())
	}
}

func (r *secretSourceResource) list(ctx context.Context) (*secretSourcesAPI, error) {
	var out secretSourcesAPI
	return &out, r.c.Get(ctx, client.OpListSecretSources, nil, nil, &out)
}

// sealed seals the credential JSON to every live server in the source's scope (as the console's sealForServers), once
// trust has checked every one's signature over its key (docs/agent-keys.md §8.1).
func (r *secretSourceResource) sealed(ctx context.Context, envs []string, credJSON string, trust *sealTrust) (map[string]any, error) {
	l, err := r.list(ctx)
	if err != nil {
		return nil, err
	}
	type target struct{ agent, recipient string }
	var targets []target
	var claims []recipientClaim
	for _, s := range l.Servers {
		if s.Recipient == nil || *s.Recipient == "" {
			continue
		}
		in := len(envs) == 0
		for _, e := range s.Environments {
			in = in || contains(envs, e)
		}
		if !in {
			continue
		}
		targets = append(targets, target{s.AgentID, *s.Recipient})
		claims = append(claims, recipientClaim{Agent: s.AgentID, Recipient: *s.Recipient, Attestation: s.RecipientAttestation})
	}
	if len(claims) > 0 {
		if err := trust.recipients(claims); err != nil {
			return nil, err
		}
	}
	out := map[string]any{}
	for _, t := range targets {
		ct, err := client.Seal(t.recipient, credJSON)
		if err != nil {
			return nil, err
		}
		out[t.agent] = ct
	}
	if len(out) == 0 {
		if len(envs) > 0 {
			return nil, errorf("no server serves %s yet: deploy a service there first (the credential is sealed to their servers)", strings.Join(envs, ", "))
		}
		return nil, errorf("the organisation has no server to seal the credential to yet: enrol one first")
	}
	return out, nil
}

func (r *secretSourceResource) body(ctx context.Context, m *secretSourceModel) (map[string]any, []string) {
	b := map[string]any{"provider": m.SecretProvider.ValueString(), "allow_private": m.AllowPrivate.ValueBool()}
	for k, v := range map[string]types.String{"address": m.Address, "ca_pem": m.CaPem, "auth_method": m.AuthMethod, "mount": m.Mount, "role": m.Role, "namespace": m.Namespace, "project": m.Project, "region": m.Region, "vault_name": m.VaultName, "tenant": m.Tenant} {
		if s := str(v); s != "" {
			b[k] = s
		}
	}
	var envs []string
	if known(m.Environments) {
		m.Environments.ElementsAs(ctx, &envs, false)
	}
	sort.Strings(envs)
	b["environments"] = append([]string{}, envs...)
	return b, envs
}

// put sends the source (with the credential when send is set), waits for every server's held job, then reads it back.
func (r *secretSourceResource) put(ctx context.Context, m *secretSourceModel, cred map[string]string, send bool, trust *sealTrust) error {
	b, envs := r.body(ctx, m)
	if send && !secretSourceKeyless(m.SecretProvider.ValueString(), m.AuthMethod.ValueString()) {
		credJSON, hint, err := secretSourceCredential(m.SecretProvider.ValueString(), m.AuthMethod.ValueString(), cred)
		if err != nil {
			return err
		}
		sealed, err := r.sealed(ctx, envs, credJSON, trust)
		if err != nil {
			return err
		}
		c := map[string]any{"sealed": sealed}
		if hint != "" {
			c["hint"] = hint
		}
		b["credential"] = c
	}
	var out struct {
		Issued []struct {
			JobID string `json:"job_id"`
		} `json:"issued"`
	}
	appr, err := r.c.Do(ctx, client.OpSetSecretSource, client.Params{"source": m.Name.ValueString()}, b, &out)
	if err != nil {
		return err
	}
	var ids []string
	if appr != nil {
		ids = appr.JobIDs()
	} else {
		for _, i := range out.Issued {
			ids = append(ids, i.JobID)
		}
	}
	if err := r.c.WaitJobs(ctx, ids); err != nil {
		return err
	}
	return r.refresh(ctx, m, false)
}

func (r *secretSourceResource) refresh(ctx context.Context, m *secretSourceModel, drift bool) error {
	var s secretSourceAPI
	if err := r.c.Get(ctx, client.OpGetSecretSource, client.Params{"source": m.Name.ValueString()}, nil, &s); err != nil {
		return err
	}
	r.set(ctx, m, &s, drift)
	return nil
}

// secretSourceSame keeps the configured spelling when the API stored an equivalent one (a trailing slash removed from
// an address, a newline added to a PEM).
func secretSourceSame(cfg types.String, api *string, norm func(string) string) types.String {
	if api == nil || *api == "" {
		return types.StringNull()
	}
	if known(cfg) && norm(cfg.ValueString()) == norm(*api) {
		return cfg
	}
	return types.StringValue(*api)
}

// set copies the API's view; drift (a refresh, not an apply's own read-back) marks servers that should get it again.
func (r *secretSourceResource) set(ctx context.Context, m *secretSourceModel, s *secretSourceAPI, drift bool) {
	same := func(x string) string { return x }
	m.ID = types.StringValue(s.Name)
	m.Name = types.StringValue(s.Name)
	m.SecretProvider = types.StringValue(s.Provider)
	m.Address = secretSourceSame(m.Address, s.Config.Address, func(x string) string { return strings.TrimRight(strings.TrimSpace(x), "/") })
	m.AllowPrivate = types.BoolValue(s.Config.AllowPrivate)
	m.CaPem = secretSourceSame(m.CaPem, s.Config.CaPem, strings.TrimSpace)
	m.AuthMethod = secretSourceSame(m.AuthMethod, s.Config.AuthMethod, same)
	if m.Mount.IsNull() && s.Config.Mount != nil && s.Config.AuthMethod != nil && *s.Config.Mount == *s.Config.AuthMethod {
		m.Mount = types.StringNull() // the default mount, unset in the configuration
	} else {
		m.Mount = secretSourceSame(m.Mount, s.Config.Mount, strings.TrimSpace)
	}
	m.Role = secretSourceSame(m.Role, s.Config.Role, strings.TrimSpace)
	m.Namespace = secretSourceSame(m.Namespace, s.Config.Namespace, strings.TrimSpace)
	m.Project = secretSourceSame(m.Project, s.Config.Project, strings.TrimSpace)
	m.Region = secretSourceSame(m.Region, s.Config.Region, strings.TrimSpace)
	m.VaultName = secretSourceSame(m.VaultName, s.Config.VaultName, strings.TrimSpace)
	m.Tenant = secretSourceSame(m.Tenant, s.Config.Tenant, strings.TrimSpace)
	if len(s.Environments) == 0 {
		m.Environments = types.SetNull(types.StringType)
	} else {
		m.Environments = stringsToSet(s.Environments)
	}
	m.Host = types.StringValue(s.Host)
	m.Keyless = types.BoolValue(s.Keyless)
	states := map[string]string{}
	var resend []string
	for _, sv := range s.Servers {
		if !sv.InScope {
			if sv.State != "not_set" && sv.State != "removed" {
				states[sv.AgentID] = sv.State
			}
			continue
		}
		states[sv.AgentID] = sv.State
		// A server in scope that does not hold the source: enrolled since (no ciphertext), or its job failed or
		// expired. A changed version makes the plan send the source (and the credential) to it again.
		if (!s.Keyless && !sv.HasCredential) || sv.State == "failed" || sv.State == "expired" || sv.State == "not_set" {
			resend = append(resend, sv.AgentID)
		}
	}
	sm, _ := types.MapValueFrom(ctx, types.StringType, states)
	m.ServerStates = sm
	m.UsedBy = stringList(append([]string{}, s.UsedBy...))
	if drift && len(resend) > 0 {
		sort.Strings(resend)
		m.CredentialVersion = types.StringValue(str(m.CredentialVersion) + " (not set on " + strings.Join(resend, ", ") + ")")
	}
	m.CredentialWO = types.MapNull(types.StringType)
}

func (r *secretSourceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m secretSourceModel
	var wo types.Map
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credential_wo"), &wo)...)
	cred := mapOf(ctx, wo, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: each server's key is pinned on first use
	err := r.put(ctx, &m, cred, true, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Setting the secret manager failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *secretSourceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m secretSourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.refresh(ctx, &m, true)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the secret manager failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *secretSourceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st secretSourceModel
	var wo types.Map
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credential_wo"), &wo)...)
	cred := mapOf(ctx, wo, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	// Without a new credential a change keeps the ciphertexts the servers have (the API cannot re-seal, and must
	// not); a new version, scope or sign-in method sends it again, sealed to every server now in scope.
	send := !m.CredentialVersion.Equal(st.CredentialVersion) || !m.Environments.Equal(st.Environments) || !m.AuthMethod.Equal(st.AuthMethod)
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.put(ctx, &m, cred, send, trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the secret manager failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *secretSourceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m secretSourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteSecretSource, client.Params{"source": m.Name.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the secret manager failed", err)
	}
}

func (r *secretSourceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !secretSourceNameRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a secret manager's name such as vault or vault-eu, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
