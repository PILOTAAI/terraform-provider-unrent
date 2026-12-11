package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_sso_connection, an OpenID Connect or SAML connection to the
// organisation's identity provider (at most 5). Owner-only, as in the console. A connection starts disabled: a person
// (an owner) passes a test sign-in with its current settings in a browser, from Settings → Single sign-on, and only
// then can `enabled = true` apply; any change to how sign-in works makes a new version and turns it off until it is
// tested again. That browser step is the console's and stays human (docs/terraform-v2.md §2). The OIDC client secret
// is write-only: sent once (and whenever client_secret_version changes), kept by Unrent only sealed, never returned.

import (
	"context"
	"errors"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var ssoConnectionIDRe = regexpMust(`^ssoc_[0-9a-z]{20}$`)

// ssoConnectionAPI is the SsoConnection component (never the client secret).
type ssoConnectionAPI struct {
	ID        string         `json:"id"`
	Protocol  string         `json:"protocol"`
	Idp       string         `json:"idp"`
	Name      string         `json:"name"`
	Enabled   bool           `json:"enabled"`
	Version   int64          `json:"version"`
	Tested    bool           `json:"tested"`
	HasSecret bool           `json:"has_secret"`
	Config    map[string]any `json:"config"`
	SP        struct {
		RedirectURI string `json:"redirect_uri"`
		EntityID    string `json:"entity_id"`
		AcsURL      string `json:"acs_url"`
		MetadataURL string `json:"metadata_url"`
	} `json:"sp"`
}

type ssoConnectionResource struct{ base }

func newSsoConnectionResource() resource.Resource { return &ssoConnectionResource{} }

type ssoConnectionModel struct {
	ID                  types.String `tfsdk:"id"`
	Protocol            types.String `tfsdk:"protocol"`
	Idp                 types.String `tfsdk:"idp"`
	Name                types.String `tfsdk:"name"`
	Enabled             types.Bool   `tfsdk:"enabled"`
	Issuer              types.String `tfsdk:"issuer"`
	ClientID            types.String `tfsdk:"client_id"`
	ClientSecretWO      types.String `tfsdk:"client_secret_wo"`
	ClientSecretVersion types.String `tfsdk:"client_secret_version"`
	Auth                types.String `tfsdk:"auth"`
	Scopes              types.List   `tfsdk:"scopes"`
	EmailClaim          types.String `tfsdk:"email_claim"`
	NameClaim           types.String `tfsdk:"name_claim"`
	GroupsClaim         types.String `tfsdk:"groups_claim"`
	IdpEntityID         types.String `tfsdk:"idp_entity_id"`
	SsoURL              types.String `tfsdk:"sso_url"`
	Certs               types.List   `tfsdk:"certs"`
	NameIDFormat        types.String `tfsdk:"name_id_format"`
	EmailAttribute      types.String `tfsdk:"email_attribute"`
	SubjectAttribute    types.String `tfsdk:"subject_attribute"`
	NameAttribute       types.String `tfsdk:"name_attribute"`
	GroupsAttribute     types.String `tfsdk:"groups_attribute"`
	Version             types.Int64  `tfsdk:"version"`
	Tested              types.Bool   `tfsdk:"tested"`
	RedirectURI         types.String `tfsdk:"redirect_uri"`
	EntityID            types.String `tfsdk:"entity_id"`
	AcsURL              types.String `tfsdk:"acs_url"`
	MetadataURL         types.String `tfsdk:"metadata_url"`
}

// ssoConnectionStringFields: the configuration's string attributes and their API names, per protocol.
var ssoConnectionStringFields = map[string][]string{
	"oidc": {"issuer", "client_id", "auth", "email_claim", "name_claim", "groups_claim"},
	"saml": {"idp_entity_id", "sso_url", "name_id_format", "email_attribute", "subject_attribute", "name_attribute", "groups_attribute"},
}

func (m *ssoConnectionModel) strField(name string) *types.String {
	switch name {
	case "issuer":
		return &m.Issuer
	case "client_id":
		return &m.ClientID
	case "auth":
		return &m.Auth
	case "email_claim":
		return &m.EmailClaim
	case "name_claim":
		return &m.NameClaim
	case "groups_claim":
		return &m.GroupsClaim
	case "idp_entity_id":
		return &m.IdpEntityID
	case "sso_url":
		return &m.SsoURL
	case "name_id_format":
		return &m.NameIDFormat
	case "email_attribute":
		return &m.EmailAttribute
	case "subject_attribute":
		return &m.SubjectAttribute
	case "name_attribute":
		return &m.NameAttribute
	case "groups_attribute":
		return &m.GroupsAttribute
	}
	return nil
}

func (r *ssoConnectionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sso_connection"
}

func (r *ssoConnectionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	opt := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: desc, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	}
	sp := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An OpenID Connect or SAML connection to the organisation's identity provider (at most 5). Needs an **owner's** token with the `manage` scope. It starts disabled: an owner passes a **test sign-in in a browser** (Settings → Single sign-on → Test) with its current settings, then `enabled = true` applies; any change to how sign-in works makes a new `version` and turns it off until it is tested again, as in the console. The OIDC client secret is write-only (kept by Unrent only sealed, never returned). Enforcement, domains and SCIM are `unrent_sso`'s.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`ssoc_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"protocol": schema.StringAttribute{
				Required: true, MarkdownDescription: "`oidc` or `saml`.",
				Validators:    []validator.String{stringvalidator.OneOf("oidc", "saml")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"idp": schema.StringAttribute{
				Required: true, MarkdownDescription: "`okta`, `entra`, `google`, `auth0`, `keycloak`, `zitadel`, `authentik` or `generic` (sets the default claim names).",
				Validators:    []validator.String{stringvalidator.OneOf("okta", "entra", "google", "auth0", "keycloak", "zitadel", "authentik", "generic")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "1–64 characters.", Validators: []validator.String{stringvalidator.LengthBetween(1, 64)}},
			"enabled": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Sign-in through it is on. Applies only after a test sign-in passed with the current settings (an owner, in a browser); a new connection is added with `false` (it cannot have been tested yet).",
			},
			"issuer":    schema.StringAttribute{Optional: true, MarkdownDescription: "OIDC: the issuer (`https://`; its discovery document is fetched when it is set).", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^https://`), "an https:// URL")}},
			"client_id": schema.StringAttribute{Optional: true, MarkdownDescription: "OIDC: the client id."},
			"client_secret_wo": schema.StringAttribute{
				Optional: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "OIDC: the client secret (write-only). Sent on create and whenever `client_secret_version` changes; kept by Unrent only sealed, never returned. Not needed with `auth = \"none\"`.",
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 512)},
			},
			"client_secret_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `client_secret_wo` (a new version: test and enable again)."},
			"auth":                  opt("OIDC: `client_secret_basic` (default), `client_secret_post` or `none`."),
			"scopes": schema.ListAttribute{
				ElementType: types.StringType, Optional: true, Computed: true, MarkdownDescription: "OIDC: the scopes asked for (`openid` is always first).",
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"email_claim":   opt("OIDC: the claim with the email (default per `idp`)."),
			"name_claim":    opt("OIDC: the claim with the display name."),
			"groups_claim":  opt("OIDC: the claim with the groups (for the mappings of `unrent_sso`)."),
			"idp_entity_id": schema.StringAttribute{Optional: true, MarkdownDescription: "SAML: the identity provider's entity id."},
			"sso_url":       schema.StringAttribute{Optional: true, MarkdownDescription: "SAML: the identity provider's sign-in URL (`https://`).", Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^https://`), "an https:// URL")}},
			"certs": schema.ListAttribute{
				ElementType: types.StringType, Optional: true, MarkdownDescription: "SAML: one to three signing certificates (PEM). Sent when they change; Unrent keeps their DER, so the state keeps the configuration's text.",
			},
			"name_id_format":    opt("SAML: the NameID format URN."),
			"email_attribute":   opt("SAML: the attribute with the email."),
			"subject_attribute": opt("SAML: the attribute with the stable subject."),
			"name_attribute":    opt("SAML: the attribute with the display name."),
			"groups_attribute":  opt("SAML: the attribute with the groups."),
			"version":           schema.Int64Attribute{Computed: true, MarkdownDescription: "Goes up with every change to how sign-in works."},
			"tested":            schema.BoolAttribute{Computed: true, MarkdownDescription: "A test sign-in passed with the current settings."},
			"redirect_uri":      sp("OIDC: the redirect URI to register at the identity provider."),
			"entity_id":         sp("SAML: the service provider entity id to give the identity provider."),
			"acs_url":           sp("SAML: the assertion consumer service URL."),
			"metadata_url":      sp("SAML: the service provider metadata URL."),
		},
	}
}

// ModifyPlan refuses enabled = true on a connection that does not exist yet: no test sign-in can have passed with
// settings that do not exist, so it could only be added disabled (and the plan would not match the result).
func (r *ssoConnectionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var en types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("enabled"), &en)...)
	if known(en) && en.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("enabled"), "A new SSO connection starts disabled",
			"Add it with enabled = false (the default). Then an owner passes a test sign-in with its settings in a browser (Settings → Single sign-on → Test in the Unrent console), and enabled = true applies.")
	}
}

func (r *ssoConnectionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m ssoConnectionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Protocol) {
		return
	}
	proto := m.Protocol.ValueString()
	other := map[string]string{"oidc": "saml", "saml": "oidc"}[proto]
	for _, f := range ssoConnectionStringFields[other] {
		if v := m.strField(f); v != nil && known(*v) {
			resp.Diagnostics.AddAttributeError(path.Root(f), "Not a "+proto+" setting", f+" is for "+other+" connections.")
		}
	}
	if proto == "saml" && (known(m.ClientSecretWO) || known(m.Scopes)) {
		resp.Diagnostics.AddError("Not a saml setting", "client_secret_wo and scopes are for oidc connections.")
	}
	if proto == "oidc" && known(m.Certs) {
		resp.Diagnostics.AddAttributeError(path.Root("certs"), "Not an oidc setting", "certs are for saml connections.")
	}
	need := map[string][]string{"oidc": {"issuer", "client_id"}, "saml": {"idp_entity_id", "sso_url"}}[proto]
	for _, f := range need {
		if v := m.strField(f); v != nil && v.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(f), "Missing "+f, f+" is required for "+proto+" connections.")
		}
	}
	if proto == "saml" && m.Certs.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("certs"), "Missing certs", "certs (the identity provider's signing certificates, PEM) are required for saml connections.")
	}
	if known(m.Scopes) {
		var s []string
		resp.Diagnostics.Append(m.Scopes.ElementsAs(ctx, &s, false)...)
		if len(s) == 0 || s[0] != "openid" {
			resp.Diagnostics.AddAttributeError(path.Root("scopes"), "openid first", "scopes start with openid (Unrent always asks for it).")
		}
	}
}

// body is what to send: the name and every configured setting, the secret when given, the certs when they changed.
func (r *ssoConnectionResource) body(ctx context.Context, m *ssoConnectionModel, prior *ssoConnectionModel, secret string, diags *diag.Diagnostics) map[string]any {
	b := map[string]any{"name": m.Name.ValueString()}
	for _, f := range ssoConnectionStringFields[m.Protocol.ValueString()] {
		if v := m.strField(f); v != nil && known(*v) {
			b[f] = v.ValueString()
		}
	}
	if known(m.Scopes) {
		var s []string
		diags.Append(m.Scopes.ElementsAs(ctx, &s, false)...)
		b["scopes"] = s
	}
	if known(m.Certs) && (prior == nil || !prior.Certs.Equal(m.Certs)) {
		var s []string
		diags.Append(m.Certs.ElementsAs(ctx, &s, false)...)
		b["certs"] = s
	}
	if secret != "" {
		b["client_secret"] = secret
	}
	return b
}

// set copies the API's view into the model; certs and the secret stay as configured (Unrent never returns them).
func (r *ssoConnectionResource) set(ctx context.Context, m *ssoConnectionModel, a *ssoConnectionAPI, diags *diag.Diagnostics) {
	m.ID = types.StringValue(a.ID)
	m.Protocol = types.StringValue(a.Protocol)
	m.Idp = types.StringValue(a.Idp)
	m.Name = types.StringValue(a.Name)
	m.Enabled = types.BoolValue(a.Enabled)
	m.Version = types.Int64Value(a.Version)
	m.Tested = types.BoolValue(a.Tested)
	for _, f := range ssoConnectionStringFields[a.Protocol] {
		v := m.strField(f)
		switch x := a.Config[f].(type) {
		case string:
			*v = types.StringValue(x)
		case nil:
			*v = types.StringNull()
		}
	}
	if a.Protocol == "oidc" {
		var s []string
		if raw, ok := a.Config["scopes"].([]any); ok {
			for _, x := range raw {
				if t, ok := x.(string); ok {
					s = append(s, t)
				}
			}
		}
		l, d := types.ListValueFrom(ctx, types.StringType, s)
		diags.Append(d...)
		m.Scopes = l
	} else {
		m.Scopes = types.ListNull(types.StringType)
	}
	if a.Protocol == "saml" {
		for _, f := range ssoConnectionStringFields["oidc"] {
			*m.strField(f) = types.StringNull()
		}
	} else {
		for _, f := range ssoConnectionStringFields["saml"] {
			*m.strField(f) = types.StringNull()
		}
	}
	m.RedirectURI = types.StringValue(a.SP.RedirectURI)
	m.EntityID = types.StringValue(a.SP.EntityID)
	m.AcsURL = types.StringValue(a.SP.AcsURL)
	m.MetadataURL = types.StringValue(a.SP.MetadataURL)
	m.ClientSecretWO = types.StringNull()
}

type ssoConnectionOut struct {
	Connection ssoConnectionAPI `json:"connection"`
}

// ssoConnectionUntested says how to get past the browser test.
const ssoConnectionUntested = "The connection is disabled until an owner passes a test sign-in with its current settings: open Settings → Single sign-on in the Unrent console, run Test on this connection in a browser, then apply again."

func ssoConnectionNeedsTest(err error) bool {
	var e *client.Error
	return errors.As(err, &e) && e.Status == 409 && strings.Contains(e.Message, "test sign-in")
}

func (r *ssoConnectionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ssoConnectionModel
	var sec types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("client_secret_wo"), &sec)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b := r.body(ctx, &m, nil, str(sec), &resp.Diagnostics)
	b["protocol"] = m.Protocol.ValueString()
	b["idp"] = m.Idp.ValueString()
	var out ssoConnectionOut
	if _, err := r.c.Do(ctx, client.OpCreateSsoConnection, nil, b, &out); err != nil {
		fail(&resp.Diagnostics, "Adding the SSO connection failed", err)
		return
	}
	certs := m.Certs
	r.set(ctx, &m, &out.Connection, &resp.Diagnostics)
	m.Certs = certs
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ssoConnectionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ssoConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out ssoConnectionOut
	err := r.c.Get(ctx, client.OpGetSsoConnection, client.Params{"connection": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the SSO connection failed", err)
		return
	}
	certs := m.Certs
	r.set(ctx, &m, &out.Connection, &resp.Diagnostics)
	m.Certs = certs
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ssoConnectionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, prior ssoConnectionModel
	var sec types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("client_secret_wo"), &sec)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := client.Params{"connection": prior.ID.ValueString()}
	secret := ""
	if str(m.ClientSecretVersion) != str(prior.ClientSecretVersion) {
		secret = str(sec)
	}
	want := m.Enabled.ValueBool()
	certs := m.Certs
	var out ssoConnectionOut
	b := r.body(ctx, &m, &prior, secret, &resp.Diagnostics)
	// Settings first (a changed setting turns the connection off), then enabled.
	if _, err := r.c.Do(ctx, client.OpUpdateSsoConnection, id, b, &out); err != nil {
		fail(&resp.Diagnostics, "Changing the SSO connection failed", err)
		return
	}
	if out.Connection.Enabled != want {
		var en ssoConnectionOut
		_, err := r.c.Do(ctx, client.OpUpdateSsoConnection, id, map[string]any{"enabled": want}, &en)
		if err != nil {
			r.set(ctx, &m, &out.Connection, &resp.Diagnostics)
			m.Certs = certs
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			if ssoConnectionNeedsTest(err) {
				resp.Diagnostics.AddError("Enabling the SSO connection needs a test sign-in", ssoConnectionUntested)
				return
			}
			fail(&resp.Diagnostics, "Changing the SSO connection failed", err)
			return
		}
		out = en
	}
	r.set(ctx, &m, &out.Connection, &resp.Diagnostics)
	m.Certs = certs
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ssoConnectionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ssoConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteSsoConnection, client.Params{"connection": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Deleting the SSO connection failed", err)
	}
}

func (r *ssoConnectionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !ssoConnectionIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected ssoc_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
