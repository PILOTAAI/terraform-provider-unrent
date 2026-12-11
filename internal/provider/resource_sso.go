package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_sso, the organisation's single sign-on and SCIM settings: the email
// domains it claims (verified by a DNS TXT record), enforcement, the break-glass owners, JIT and the group mappings,
// and SCIM on or off. The console's operations with the console's roles (docs/sso.md §9.1): what decides who signs in
// as whom is the owner's, so this resource needs an owner's token. What the console asks of a person stays with a
// person: enforcement needs a connection whose current settings passed a test sign-in in a browser
// (unrent_sso_connection), a verified domain and a break-glass owner with a passkey; the API says which is missing.
//
// SCIM: the token the identity provider presents is made on the caller's machine (the ephemeral unrent_scim_token)
// and sent write-only (scim_token_wo), so it is never in the plan, the state or an API answer; Unrent keeps its
// SHA-256 only. Change scim_version to rotate: the new token goes in and the one this resource set before is revoked.

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	ssoScimTokenRe  = regexpMust(`^unr_scim_[A-Za-z0-9_-]{43}$`)
	ssoDomainNameRe = regexpMust(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// ssoStateAPI is the SsoState component.
type ssoStateAPI struct {
	Settings struct {
		Enforced     bool   `json:"enforced"`
		JIT          bool   `json:"jit"`
		DefaultRole  string `json:"default_role"`
		RoleMappings []struct {
			Group string `json:"group"`
			Role  string `json:"role"`
		} `json:"role_mappings"`
		ProjectMappings []struct {
			Group   string `json:"group"`
			Project string `json:"project"`
			Role    string `json:"role"`
		} `json:"project_mappings"`
	} `json:"settings"`
	Domains []struct {
		Domain   string `json:"domain"`
		Verified bool   `json:"verified"`
		Record   struct {
			Value string `json:"value"`
		} `json:"record"`
	} `json:"domains"`
	Breakglass []struct {
		UserID string `json:"user_id"`
	} `json:"breakglass"`
	Connections []string     `json:"connections"`
	Scim        scimStateAPI `json:"scim"`
}

// scimStateAPI is the ScimState component.
type scimStateAPI struct {
	BaseURL string `json:"base_url"`
	Enabled bool   `json:"enabled"`
	Tokens  []struct {
		ID        string `json:"id"`
		RevokedAt *int64 `json:"revoked_at"`
	} `json:"tokens"`
}

func (s scimStateAPI) live(id string) bool {
	for _, t := range s.Tokens {
		if t.ID == id && t.RevokedAt == nil {
			return true
		}
	}
	return false
}

type ssoRoleMappingModel struct {
	Group types.String `tfsdk:"group"`
	Role  types.String `tfsdk:"role"`
}

type ssoProjectMappingModel struct {
	Group     types.String `tfsdk:"group"`
	ProjectID types.String `tfsdk:"project_id"`
	Role      types.String `tfsdk:"role"`
}

var (
	ssoRoleMappingType    = types.ObjectType{AttrTypes: map[string]attr.Type{"group": types.StringType, "role": types.StringType}}
	ssoProjectMappingType = types.ObjectType{AttrTypes: map[string]attr.Type{"group": types.StringType, "project_id": types.StringType, "role": types.StringType}}
)

type ssoResource struct{ base }

func newSsoResource() resource.Resource { return &ssoResource{} }

type ssoModel struct {
	ID                   types.String `tfsdk:"id"`
	Domains              types.Set    `tfsdk:"domains"`
	VerifiedDomains      types.Set    `tfsdk:"verified_domains"`
	VerificationTXTValue types.String `tfsdk:"verification_txt_value"`
	Enforced             types.Bool   `tfsdk:"enforced"`
	BreakglassOwnerIDs   types.Set    `tfsdk:"breakglass_owner_ids"`
	JIT                  types.Bool   `tfsdk:"jit"`
	DefaultRole          types.String `tfsdk:"default_role"`
	RoleMappings         types.List   `tfsdk:"role_mappings"`
	ProjectMappings      types.List   `tfsdk:"project_mappings"`
	ScimEnabled          types.Bool   `tfsdk:"scim_enabled"`
	ScimTokenWO          types.String `tfsdk:"scim_token_wo"`
	ScimVersion          types.String `tfsdk:"scim_version"`
	ScimCredentialID     types.String `tfsdk:"scim_credential_id"`
	ScimBaseURL          types.String `tfsdk:"scim_base_url"`
}

func (r *ssoResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sso"
}

func (r *ssoResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	mappable := []validator.String{stringvalidator.OneOf("admin", "developer", "viewer")}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organisation's single sign-on and SCIM settings (one per organisation): the email domains it claims, enforcement, the break-glass owners, JIT and group mappings, and SCIM on or off. Connections are `unrent_sso_connection`. Needs an **owner's** token with the `manage` scope (as in the console, whoever controls a domain claim, enforcement or SCIM controls who signs in as whom). What the console asks of a person stays so: `enforced = true` needs a connection that passed a test sign-in in a browser with its current settings, a verified domain and a break-glass owner with a passkey. Attributes left unset are left as they are. Destroying it turns enforcement off, revokes the SCIM token it set, gives up its domains and clears the break-glass list.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The organisation id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"domains": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "Email domains claimed for SSO (at most 20). Each is verified by a DNS TXT record named `_unrent-challenge.<domain>` with the value `verification_txt_value`; the provider looks for it on every apply that changes this resource. A domain verified by another organisation stays theirs while their record is there.",
				Validators:          []validator.Set{ssoDomainSetValidator{}},
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"verified_domains":       schema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "The domains whose TXT record was found."},
			"verification_txt_value": schema.StringAttribute{Computed: true, MarkdownDescription: "The value of every domain's `_unrent-challenge.<domain>` TXT record (the same for all domains of the organisation).", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"enforced": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Members sign in only through the identity provider; break-glass owners keep their passkeys. Set last in an apply (turned off first).",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"breakglass_owner_ids": schema.SetAttribute{
				ElementType: types.StringType, Optional: true, Computed: true,
				MarkdownDescription: "Owners (`usr_…`, up to 10) who keep signing in with their passkey while SSO is enforced; each needs a passkey not added in an SSO session.",
				Validators:          []validator.Set{ssoUserSetValidator{}},
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"jit":          schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Create members at their first SSO sign-in.", PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}},
			"default_role": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The role of a member JIT creates when no mapping applies: `admin`, `developer` or `viewer`.", Validators: mappable, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"role_mappings": schema.ListNestedAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Identity-provider group → organisation role.",
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"group": schema.StringAttribute{Required: true},
					"role":  schema.StringAttribute{Required: true, Validators: mappable},
				}},
			},
			"project_mappings": schema.ListNestedAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Identity-provider group → role in one project.",
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"group":      schema.StringAttribute{Required: true},
					"project_id": schema.StringAttribute{Required: true, Validators: []validator.String{projectValidator()}},
					"role":       schema.StringAttribute{Required: true, Validators: mappable},
				}},
			},
			"scim_enabled": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "SCIM on (a live token; turning it on needs `scim_token_wo`) or off (every SCIM token is revoked; members it provisioned stay).",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"scim_token_wo": schema.StringAttribute{
				Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The SCIM token the identity provider presents (write-only): `unr_scim_` and 43 base64url characters, made on your machine by the ephemeral `unrent_scim_token`. Sent when SCIM is turned on and whenever `scim_version` changes; Unrent keeps only its SHA-256.",
				Validators:          []validator.String{stringvalidator.RegexMatches(ssoScimTokenRe, "unr_scim_ and 43 base64url characters (use the ephemeral unrent_scim_token)")},
			},
			"scim_version":       schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `scim_token_wo` (the token this resource set before is revoked). Give the identity provider the same token in the same apply."},
			"scim_credential_id": schema.StringAttribute{Computed: true, MarkdownDescription: "The SCIM token this resource set (`scim_…`; never its value).", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"scim_base_url":      schema.StringAttribute{Computed: true, MarkdownDescription: "The SCIM 2.0 base URL to give the identity provider.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

// ssoDomainSetValidator: lower-case domain names.
type ssoDomainSetValidator struct{}

func (ssoDomainSetValidator) Description(context.Context) string { return "lower-case domain names" }
func (ssoDomainSetValidator) MarkdownDescription(context.Context) string {
	return "lower-case domain names"
}
func (ssoDomainSetValidator) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if !known(req.ConfigValue) {
		return
	}
	var ds []string
	resp.Diagnostics.Append(req.ConfigValue.ElementsAs(ctx, &ds, true)...)
	if len(ds) > 20 {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many domains", "at most 20")
	}
	for _, d := range ds {
		if !ssoDomainNameRe.MatchString(d) || len(d) > 253 {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid domain", d+" is not a lower-case domain name like example.com")
		}
	}
}

// ssoUserSetValidator: user ids, at most 10.
type ssoUserSetValidator struct{}

func (ssoUserSetValidator) Description(context.Context) string         { return "up to 10 user ids" }
func (ssoUserSetValidator) MarkdownDescription(context.Context) string { return "up to 10 user ids" }
func (ssoUserSetValidator) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if !known(req.ConfigValue) {
		return
	}
	var us []string
	resp.Diagnostics.Append(req.ConfigValue.ElementsAs(ctx, &us, true)...)
	if len(us) > 10 {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many break-glass owners", "at most 10")
	}
	for _, u := range us {
		if !memberUserIDRe.MatchString(u) {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid user id", u+" is not a user id (usr_…)")
		}
	}
}

func (r *ssoResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m ssoModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(m.ScimEnabled) && !m.ScimEnabled.ValueBool() && known(m.ScimTokenWO) {
		resp.Diagnostics.AddAttributeError(path.Root("scim_token_wo"), "SCIM is off", "scim_token_wo is only sent while scim_enabled is true.")
	}
}

// ModifyPlan: a new scim_version, or SCIM turned on or off, changes which token this resource set (known after apply).
func (r *ssoResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state ssoModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.ScimVersion.Equal(state.ScimVersion) || (known(plan.ScimEnabled) && !plan.ScimEnabled.Equal(state.ScimEnabled)) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("scim_credential_id"), types.StringUnknown())...)
	}
}

func ssoGet(ctx context.Context, c *client.Client) (*ssoStateAPI, error) {
	var out struct {
		Sso ssoStateAPI `json:"sso"`
	}
	if err := c.Get(ctx, client.OpGetSso, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out.Sso, nil
}

func ssoStrings(ctx context.Context, v types.Set, diags *diag.Diagnostics) []string {
	var out []string
	if known(v) {
		diags.Append(v.ElementsAs(ctx, &out, false)...)
	}
	sort.Strings(out)
	return out
}

func ssoSet(ctx context.Context, xs []string, diags *diag.Diagnostics) types.Set {
	if xs == nil {
		xs = []string{}
	}
	sort.Strings(xs)
	s, d := types.SetValueFrom(ctx, types.StringType, xs)
	diags.Append(d...)
	return s
}

func ssoSameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// set copies what the API holds into the model (the SCIM token this resource set: its id while it is live).
func (r *ssoResource) set(ctx context.Context, m *ssoModel, s *ssoStateAPI, diags *diag.Diagnostics) {
	m.ID = types.StringValue(r.c.Org)
	var domains, verified, bg []string
	value := ""
	for _, d := range s.Domains {
		domains = append(domains, d.Domain)
		if d.Verified {
			verified = append(verified, d.Domain)
		}
		if d.Record.Value != "" {
			value = d.Record.Value
		}
	}
	for _, b := range s.Breakglass {
		bg = append(bg, b.UserID)
	}
	m.Domains = ssoSet(ctx, domains, diags)
	m.VerifiedDomains = ssoSet(ctx, verified, diags)
	if value != "" || m.VerificationTXTValue.IsUnknown() {
		m.VerificationTXTValue = types.StringValue(value)
	}
	m.Enforced = types.BoolValue(s.Settings.Enforced)
	m.BreakglassOwnerIDs = ssoSet(ctx, bg, diags)
	m.JIT = types.BoolValue(s.Settings.JIT)
	m.DefaultRole = types.StringValue(s.Settings.DefaultRole)
	rms := []ssoRoleMappingModel{}
	for _, x := range s.Settings.RoleMappings {
		rms = append(rms, ssoRoleMappingModel{Group: types.StringValue(x.Group), Role: types.StringValue(x.Role)})
	}
	l, d := types.ListValueFrom(ctx, ssoRoleMappingType, rms)
	diags.Append(d...)
	m.RoleMappings = l
	pms := []ssoProjectMappingModel{}
	for _, x := range s.Settings.ProjectMappings {
		pms = append(pms, ssoProjectMappingModel{Group: types.StringValue(x.Group), ProjectID: types.StringValue(x.Project), Role: types.StringValue(x.Role)})
	}
	l, d = types.ListValueFrom(ctx, ssoProjectMappingType, pms)
	diags.Append(d...)
	m.ProjectMappings = l
	m.ScimEnabled = types.BoolValue(s.Scim.Enabled)
	m.ScimBaseURL = types.StringValue(s.Scim.BaseURL)
	if !known(m.ScimCredentialID) || !s.Scim.live(m.ScimCredentialID.ValueString()) {
		m.ScimCredentialID = types.StringNull()
	}
	m.ScimTokenWO = types.StringNull()
}

// apply brings the organisation to the plan, in the order the API's checks need: enforcement off first, then the
// settings, domains (claimed, then verified), the break-glass list and SCIM, domains given up, enforcement on last.
func (r *ssoResource) apply(ctx context.Context, m *ssoModel, prior *ssoModel, token string, diags *diag.Diagnostics) {
	cur, err := ssoGet(ctx, r.c)
	if err != nil {
		fail(diags, "Reading single sign-on failed", err)
		return
	}
	do := func(summary string, op client.Operation, p client.Params, body any, out any) bool {
		if _, err := r.c.Do(ctx, op, p, body, out); err != nil {
			fail(diags, summary, err)
			return false
		}
		return true
	}
	if known(m.Enforced) && !m.Enforced.ValueBool() && cur.Settings.Enforced {
		if !do("Turning SSO enforcement off failed", client.OpSetSsoEnforcement, nil, map[string]any{"enforced": false}, nil) {
			return
		}
	}
	// JIT, the default role, the mappings: only what differs.
	settings := map[string]any{}
	if known(m.JIT) && m.JIT.ValueBool() != cur.Settings.JIT {
		settings["jit"] = m.JIT.ValueBool()
	}
	if known(m.DefaultRole) && m.DefaultRole.ValueString() != cur.Settings.DefaultRole {
		settings["default_role"] = m.DefaultRole.ValueString()
	}
	if known(m.RoleMappings) {
		var rms []ssoRoleMappingModel
		diags.Append(m.RoleMappings.ElementsAs(ctx, &rms, false)...)
		out := []map[string]any{}
		for _, x := range rms {
			out = append(out, map[string]any{"group": x.Group.ValueString(), "role": x.Role.ValueString()})
		}
		settings["role_mappings"] = out
	}
	if known(m.ProjectMappings) {
		var pms []ssoProjectMappingModel
		diags.Append(m.ProjectMappings.ElementsAs(ctx, &pms, false)...)
		out := []map[string]any{}
		for _, x := range pms {
			out = append(out, map[string]any{"group": x.Group.ValueString(), "project": x.ProjectID.ValueString(), "role": x.Role.ValueString()})
		}
		settings["project_mappings"] = out
	}
	if len(settings) > 0 && !do("Changing the SSO settings failed", client.OpUpdateSsoSettings, nil, settings, nil) {
		return
	}
	have := map[string]bool{}
	for _, d := range cur.Domains {
		have[d.Domain] = d.Verified
	}
	want := ssoStrings(ctx, m.Domains, diags)
	for _, d := range want {
		verified, claimed := have[d]
		if !claimed && !do("Claiming "+d+" failed", client.OpAddSsoDomain, nil, map[string]any{"domain": d}, nil) {
			return
		}
		if !verified && !do("Verifying "+d+" failed", client.OpVerifySsoDomain, client.Params{"domain": d}, nil, nil) {
			return
		}
	}
	if known(m.BreakglassOwnerIDs) {
		var curBG []string
		for _, b := range cur.Breakglass {
			curBG = append(curBG, b.UserID)
		}
		wantBG := ssoStrings(ctx, m.BreakglassOwnerIDs, diags)
		if !ssoSameStrings(curBG, append([]string{}, wantBG...)) && !do("Setting the break-glass owners failed", client.OpSetSsoBreakglass, nil, map[string]any{"users": append([]string{}, wantBG...)}, nil) {
			return
		}
	}
	// SCIM.
	priorCred, priorVersion := "", ""
	if prior != nil {
		priorCred, priorVersion = str(prior.ScimCredentialID), str(prior.ScimVersion)
	}
	credLive := priorCred != "" && cur.Scim.live(priorCred)
	wantOn := known(m.ScimEnabled) && m.ScimEnabled.ValueBool()
	switch {
	case known(m.ScimEnabled) && !m.ScimEnabled.ValueBool():
		if cur.Scim.Enabled && !do("Turning SCIM off failed", client.OpDisableScim, nil, nil, nil) {
			return
		}
		m.ScimCredentialID = types.StringNull()
	case token != "" && (wantOn || !known(m.ScimEnabled)) && (!credLive || str(m.ScimVersion) != priorVersion):
		body := map[string]any{"token": token}
		if credLive {
			body["replaces"] = priorCred
		}
		var out struct {
			ID string `json:"id"`
		}
		if !do("Setting the SCIM token failed", client.OpSetScimToken, nil, body, &out) {
			return
		}
		m.ScimCredentialID = types.StringValue(out.ID)
	case wantOn && !cur.Scim.Enabled:
		diags.AddAttributeError(path.Root("scim_token_wo"), "SCIM needs a token", "Turning SCIM on needs scim_token_wo: make one with the ephemeral unrent_scim_token and give the identity provider the same value.")
		return
	default:
		if credLive {
			m.ScimCredentialID = types.StringValue(priorCred)
		} else {
			m.ScimCredentialID = types.StringNull()
		}
	}
	if known(m.Domains) {
		keep := map[string]bool{}
		for _, d := range want {
			keep[d] = true
		}
		for _, d := range cur.Domains {
			if !keep[d.Domain] && !do("Giving up "+d.Domain+" failed", client.OpDeleteSsoDomain, client.Params{"domain": d.Domain}, nil, nil) {
				return
			}
		}
	}
	if known(m.Enforced) && m.Enforced.ValueBool() && !cur.Settings.Enforced {
		if !do("Turning SSO enforcement on failed", client.OpSetSsoEnforcement, nil, map[string]any{"enforced": true}, nil) {
			return
		}
	}
	after, err := ssoGet(ctx, r.c)
	if err != nil {
		fail(diags, "Reading single sign-on failed", err)
		return
	}
	r.set(ctx, m, after, diags)
}

func (r *ssoResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ssoModel
	var tok types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("scim_token_wo"), &tok)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &m, nil, str(tok), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ssoResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ssoModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := ssoGet(ctx, r.c)
	if err != nil {
		fail(&resp.Diagnostics, "Reading single sign-on failed", err)
		return
	}
	r.set(ctx, &m, s, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ssoResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior ssoModel
	var tok types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("scim_token_wo"), &tok)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &m, &prior, str(tok), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete turns enforcement off, revokes the SCIM token this resource set, gives up its domains and clears the
// break-glass list (connections are unrent_sso_connection's; the settings stay).
func (r *ssoResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ssoModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cur, err := ssoGet(ctx, r.c)
	if err != nil {
		fail(&resp.Diagnostics, "Reading single sign-on failed", err)
		return
	}
	step := func(summary string, op client.Operation, p client.Params, body any) bool {
		if _, err := r.c.Do(ctx, op, p, body, nil); err != nil && !client.IsNotFound(err) {
			fail(&resp.Diagnostics, summary, err)
			return false
		}
		return true
	}
	if cur.Settings.Enforced && !step("Turning SSO enforcement off failed", client.OpSetSsoEnforcement, nil, map[string]any{"enforced": false}) {
		return
	}
	if id := str(m.ScimCredentialID); id != "" && cur.Scim.live(id) && !step("Revoking the SCIM token failed", client.OpRevokeScimToken, client.Params{"scimtoken": id}, nil) {
		return
	}
	for _, d := range ssoStrings(ctx, m.Domains, &resp.Diagnostics) {
		if !step("Giving up "+d+" failed", client.OpDeleteSsoDomain, client.Params{"domain": d}, nil) {
			return
		}
	}
	if len(cur.Breakglass) > 0 {
		step("Clearing the break-glass owners failed", client.OpSetSsoBreakglass, nil, map[string]any{"users": []string{}})
	}
}

func (r *ssoResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "sso" && req.ID != r.c.Org {
		resp.Diagnostics.AddError("Invalid import id", "expected sso (or the organisation id), got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), r.c.Org)...)
}
