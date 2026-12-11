package provider

// P22 B (docs/terraform-v2.md §3.B): private registries. unrent_registry_host allows a registry host (the owner's
// call); unrent_registry_credential is a username and a password for one allowed host. The password is write-only:
// sealed on this machine to each server that pulls with it (their public age recipients, from GET /registries), sent
// only as ciphertext, never in the plan, the state or a log. An image service uses a credential as
// registry_credential_id.

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	registryRe   = regexpMust(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}(?::[0-9]{1,5})?$`)
	credentialRe = regexpMust(`^rcr_[0-9a-f]{20}$`)
)

// registriesAPI is GET /registries.
type registriesAPI struct {
	Hosts []struct {
		Host    string `json:"host"`
		Builtin bool   `json:"builtin"`
	} `json:"hosts"`
	Credentials []registryCredentialAPI `json:"credentials"`
	Servers     []struct {
		ID                   string          `json:"id"`
		Recipient            string          `json:"recipient"`
		RecipientAttestation json.RawMessage `json:"recipient_attestation"` // docs/agent-keys.md §8.1
	} `json:"servers"`
}

type registryCredentialAPI struct {
	ID       string   `json:"id"`
	Registry string   `json:"registry"`
	Username string   `json:"username"`
	Servers  []string `json:"servers"`
	UsedBy   []string `json:"used_by"`
}

func registries(ctx context.Context, c *client.Client) (*registriesAPI, error) {
	var out registriesAPI
	if err := c.Get(ctx, client.OpListRegistries, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func stringsToSet(xs []string) types.Set {
	vals := make([]attr.Value, len(xs))
	for i, x := range xs {
		vals[i] = types.StringValue(x)
	}
	return types.SetValueMust(types.StringType, vals)
}

func stringList(xs []string) types.List {
	vals := make([]attr.Value, len(xs))
	for i, x := range xs {
		vals[i] = types.StringValue(x)
	}
	return types.ListValueMust(types.StringType, vals)
}

// ---------------------------------------------------------------- unrent_registry_host

type registryHostResource struct{ base }

func newRegistryHostResource() resource.Resource { return &registryHostResource{} }

type registryHostModel struct {
	ID   types.String `tfsdk:"id"`
	Host types.String `tfsdk:"host"`
}

func (r *registryHostResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_registry_host"
}

func (r *registryHostResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A private container registry host the organisation's services may pull from (docker.io, ghcr.io, public.ecr.aws, quay.io and registry.gitlab.com are always allowed). Needs the organisation's owner. Removing it needs its credentials gone first.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The host.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"host": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "e.g. `registry.example.com` or `registry.example.com:5000` (lower case, no scheme).",
				Validators:          []validator.String{stringvalidator.RegexMatches(registryRe, "a registry host such as registry.example.com[:port]"), stringvalidator.LengthAtMost(259)},
			},
		},
	}
}

func (r *registryHostResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m registryHostModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.c.Do(ctx, client.OpAddRegistryHost, nil, map[string]any{"host": m.Host.ValueString()}, nil); err != nil {
		fail(&resp.Diagnostics, "Allowing the registry host failed", err)
		return
	}
	m.ID = m.Host
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *registryHostResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m registryHostModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rg, err := registries(ctx, r.c)
	if err != nil {
		fail(&resp.Diagnostics, "Reading registries failed", err)
		return
	}
	for _, h := range rg.Hosts {
		if h.Host == m.Host.ValueString() && !h.Builtin {
			m.ID = types.StringValue(h.Host)
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *registryHostResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m registryHostModel // every attribute forces a replacement
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *registryHostResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m registryHostModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpRemoveRegistryHost, client.Params{"registry": m.Host.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Removing the registry host failed", err)
	}
}

func (r *registryHostResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !registryRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a registry host such as registry.example.com, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("host"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// ---------------------------------------------------------------- unrent_registry_credential

type registryCredentialResource struct{ base }

func newRegistryCredentialResource() resource.Resource { return &registryCredentialResource{} }

type registryCredentialModel struct {
	ID                 types.String `tfsdk:"id"`
	Registry           types.String `tfsdk:"registry"`
	Username           types.String `tfsdk:"username"`
	PasswordWO         types.String `tfsdk:"password_wo"`
	CredentialsVersion types.String `tfsdk:"credentials_version"`
	ServerIDs          types.Set    `tfsdk:"server_ids"`
	UsedBy             types.List   `tfsdk:"used_by"`
}

func (r *registryCredentialResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_registry_credential"
}

func (r *registryCredentialResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A username and password for a private registry (an allowed host: `unrent_registry_host`, or a built-in one), for image services (`unrent_service.registry_credential_id`). The password is write-only: sealed on this machine to each server that pulls with it, never in the plan or the state, never returned. Changing the username, `credentials_version` or the servers sends the password from the configuration again (sealed again); the id and the services using it stay. Needs an org admin." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`rcr_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"registry": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The registry host, e.g. `ghcr.io` or `registry.example.com:5000`.",
				Validators:          []validator.String{stringvalidator.RegexMatches(registryRe, "a registry host such as registry.example.com[:port]")},
			},
			"username": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[A-Za-z0-9._@+=-]{1,255}$`), "1–255 letters, digits and . _ @ + = -")}},
			"password_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The password or token (write-only, Terraform/OpenTofu ≥ 1.11): sealed to each server, never stored.",
			},
			"credentials_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send a new `password_wo` (any other change sends it too)."},
			"server_ids": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The servers that can open the password (`agt_…`). Unset: every server of the organisation when it is sealed; a server added later needs a new `credentials_version` (or its id here).",
				Validators:          []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(agentValidator())},
			},
			"used_by": schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The services (`<environment>/<name>`) that pull with it."},
		},
	}
}

func (r *registryCredentialResource) set(m *registryCredentialModel, c *registryCredentialAPI) {
	m.ID = types.StringValue(c.ID)
	m.Registry = types.StringValue(c.Registry)
	m.Username = types.StringValue(c.Username)
	servers := append([]string(nil), c.Servers...)
	sort.Strings(servers)
	m.ServerIDs = stringsToSet(servers)
	m.UsedBy = stringList(append([]string{}, c.UsedBy...))
	m.PasswordWO = types.StringNull()
}

// sealed is the password sealed to each target server: server_ids, or every server of the organisation. Nothing is
// sealed until trust has checked every target's signature over its key (docs/agent-keys.md §8.1).
func (r *registryCredentialResource) sealed(ctx context.Context, m *registryCredentialModel, password string, trust *sealTrust) (map[string]any, error) {
	rg, err := registries(ctx, r.c)
	if err != nil {
		return nil, err
	}
	recipients := map[string]string{}
	attestations := map[string]json.RawMessage{}
	for _, s := range rg.Servers {
		recipients[s.ID] = s.Recipient
		attestations[s.ID] = s.RecipientAttestation
	}
	var targets []string
	if known(m.ServerIDs) {
		m.ServerIDs.ElementsAs(ctx, &targets, false)
	} else {
		for id := range recipients {
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		return nil, errorf("the organisation has no server to seal the password to yet: enrol one first")
	}
	var claims []recipientClaim
	for _, id := range targets {
		rcp, ok := recipients[id]
		if !ok || rcp == "" {
			return nil, errorf("server %s is not a server of this organisation with a public key (is it enrolled?)", id)
		}
		claims = append(claims, recipientClaim{Agent: id, Recipient: rcp, Attestation: attestations[id]})
	}
	if err := trust.recipients(claims); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, id := range targets {
		ct, err := client.Seal(recipients[id], password)
		if err != nil {
			return nil, err
		}
		out[id] = ct
	}
	return out, nil
}

func (r *registryCredentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m registryCredentialModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: each server's key is pinned on first use
	sealed, err := r.sealed(ctx, &m, str(pw), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Sealing the registry password failed", err)
		return
	}
	var out registryCredentialAPI
	if _, err := r.c.Do(ctx, client.OpCreateRegistryCredential, nil, map[string]any{"registry": m.Registry.ValueString(), "username": m.Username.ValueString(), "sealed": sealed}, &out); err != nil {
		fail(&resp.Diagnostics, "Adding the registry credential failed", err)
		return
	}
	r.set(&m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *registryCredentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m registryCredentialModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out registryCredentialAPI
	err := r.c.Get(ctx, client.OpGetRegistryCredential, client.Params{"credential": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the registry credential failed", err)
		return
	}
	r.set(&m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *registryCredentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m registryCredentialModel
	var pw types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &pw)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Every change sends the password again: the API keeps no clear password to re-seal (and must not).
	trust := newSealTrust(ctx, r.c, req.Private)
	sealed, err := r.sealed(ctx, &m, str(pw), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Sealing the registry password failed", err)
		return
	}
	var out registryCredentialAPI
	if _, err := r.c.Do(ctx, client.OpReplaceRegistryCredential, client.Params{"credential": m.ID.ValueString()}, map[string]any{"username": m.Username.ValueString(), "sealed": sealed}, &out); err != nil {
		fail(&resp.Diagnostics, "Replacing the registry credential failed", err)
		return
	}
	r.set(&m, &out)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *registryCredentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m registryCredentialModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteRegistryCredential, client.Params{"credential": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Deleting the registry credential failed", err)
	}
}

func (r *registryCredentialResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !credentialRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected rcr_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
