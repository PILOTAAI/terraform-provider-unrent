package provider

// P22 D: network (docs/terraform-v2.md §3.D): unrent_tunnel — a server's Cloudflare Tunnel, as Networking → Servers →
// Cloudflare Tunnel sets it (docs/networking.md). The tunnel token is write-only: read on this machine for the tunnel
// and account it names (as the console does), then sealed here to the server's public age recipient and sent only as
// ciphertext; it is never in the plan, the state or a log, and Unrent cannot open it. A change sends the token again
// (the server's tunnel.set job replaces the running tunnel). Destroying it stops the tunnel. Needs an org admin.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"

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
	tunnelIDRe      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	tunnelAccountRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type tunnelResource struct{ base }

func newTunnelResource() resource.Resource { return &tunnelResource{} }

type tunnelModel struct {
	ID                types.String `tfsdk:"id"`
	ServerID          types.String `tfsdk:"server_id"`
	TunnelTokenWO     types.String `tfsdk:"tunnel_token_wo"`
	CredentialVersion types.String `tfsdk:"credential_version"`
	Public            types.Bool   `tfsdk:"public"`
	TunnelID          types.String `tfsdk:"tunnel_id"`
	AccountID         types.String `tfsdk:"account_id"`
	State             types.String `tfsdk:"state"`
	HostnamesState    types.String `tfsdk:"hostnames_state"`
}

func (r *tunnelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunnel"
}

func (r *tunnelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A server's Cloudflare Tunnel (`cloudflared` run by the server's agent): hostnames routed `via = \"tunnel\"` (`unrent_domain_rules`) reach the server through Cloudflare. The tunnel token is write-only: sealed on this machine to the server's public key and sent only as ciphertext, never in the plan or the state, never returned. `public = false` makes the server tunnel-only (no inbound ports). With a Cloudflare DNS connection of the tunnel's account Unrent keeps the tunnel's public hostnames (`hostnames_state` = `synced`); otherwise add them in Cloudflare (`manual`). Needs an org admin. Destroying it stops the tunnel." + serverKeyCheckDoc,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The server id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()},
				MarkdownDescription: "The server (`agt_…`, see the `unrent_servers` data source).",
			},
			"tunnel_token_wo": schema.StringAttribute{
				Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The tunnel token from Cloudflare (Zero Trust → Networks → Tunnels → the tunnel → Configure; or `cloudflare_zero_trust_tunnel_cloudflared_token`). Write-only (Terraform/OpenTofu ≥ 1.11). Sent on create and whenever another argument or `credential_version` changes.",
			},
			"credential_version": schema.StringAttribute{Optional: true, MarkdownDescription: "Change it to send `tunnel_token_wo` again (a new token). A server that runs another tunnel than this one, or whose tunnel failed, shows as a change here."},
			"public": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "The server still takes traffic on its public address. `false`: tunnel only, no inbound ports.",
			},
			"tunnel_id":       schema.StringAttribute{Computed: true, MarkdownDescription: "The tunnel's id (read from the token on this machine)."},
			"account_id":      schema.StringAttribute{Computed: true, MarkdownDescription: "The Cloudflare account id (read from the token on this machine)."},
			"state":           schema.StringAttribute{Computed: true, MarkdownDescription: "`running`, `starting`, `replacing`, `failed`, …"},
			"hostnames_state": schema.StringAttribute{Computed: true, MarkdownDescription: "`synced` (Unrent keeps the tunnel's public hostnames through a Cloudflare DNS connection of its account), `manual` or `failed`."},
		},
	}
}

// tunnelTokenParts reads the tunnel and account a Cloudflare tunnel token names (base64 JSON {a, t, s}), as the
// console's parseTunnelToken does; the secret part stays in the token.
func tunnelTokenParts(token string) (tunnelID, accountID string, err error) {
	raw := strings.TrimSpace(token)
	b, e := base64.StdEncoding.DecodeString(raw)
	if e != nil {
		b, e = base64.RawStdEncoding.DecodeString(raw)
	}
	var j struct {
		A string `json:"a"`
		T string `json:"t"`
		S string `json:"s"`
	}
	if e != nil || json.Unmarshal(b, &j) != nil {
		return "", "", errorf("tunnel_token_wo is not a Cloudflare tunnel token (base64 of {\"a\":…,\"t\":…,\"s\":…})")
	}
	t := strings.ToLower(j.T)
	if !tunnelIDRe.MatchString(t) || !tunnelAccountRe.MatchString(j.A) || len(j.S) < 40 {
		return "", "", errorf("tunnel_token_wo is not a Cloudflare tunnel token (its tunnel id, account id or secret is missing)")
	}
	return t, j.A, nil
}

func (r *tunnelResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var tok types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tunnel_token_wo"), &tok)...)
	if resp.Diagnostics.HasError() || !known(tok) {
		return
	}
	if _, _, err := tunnelTokenParts(tok.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("tunnel_token_wo"), "Invalid tunnel token", err.Error())
	}
}

// put seals the token to the server (once trust has checked its signature over its key, docs/agent-keys.md §8.1), sends
// it and waits for the server's tunnel.set job.
func (r *tunnelResource) put(ctx context.Context, m *tunnelModel, token string, trust *sealTrust) error {
	tid, acct, err := tunnelTokenParts(token)
	if err != nil {
		return err
	}
	s, err := networkServerGet(ctx, r.c, m.ServerID.ValueString())
	if err != nil {
		return err
	}
	if s.Recipient == nil || *s.Recipient == "" {
		return errorf("the server %s has no usable encryption key yet", m.ServerID.ValueString())
	}
	if !s.Capable {
		return errorf("the server %s runs an agent too old for tunnels: update it first", m.ServerID.ValueString())
	}
	if err := trust.recipients([]recipientClaim{{Agent: s.AgentID, Recipient: *s.Recipient, Attestation: s.RecipientAttestation}}); err != nil {
		return err
	}
	sealed, err := client.Seal(*s.Recipient, strings.TrimSpace(token))
	if err != nil {
		return err
	}
	body := map[string]any{"tunnel_id": tid, "account_id": acct, "token": sealed, "public": m.Public.ValueBool()}
	if err := networkServerChange(ctx, r.c, client.OpSetNetworkTunnel, m.ServerID.ValueString(), body); err != nil {
		return err
	}
	return r.refresh(ctx, m, false)
}

func (r *tunnelResource) refresh(ctx context.Context, m *tunnelModel, drift bool) error {
	s, err := networkServerGet(ctx, r.c, m.ServerID.ValueString())
	if err != nil {
		return err
	}
	t := s.Tunnel
	if t == nil || t.State == "removed" {
		return &client.Error{Op: client.OpGetNetworkServer.ID, Status: 404, Message: "the server runs no tunnel"}
	}
	m.ID = types.StringValue(s.AgentID)
	if drift {
		// Another tunnel on the server (replaced in the console), or one that failed: send the configured token again.
		var why string
		switch {
		case known(m.TunnelID) && m.TunnelID.ValueString() != t.TunnelID:
			why = "the server runs tunnel " + t.TunnelID
		case t.State == "failed":
			why = "the tunnel failed"
		}
		if why != "" {
			m.CredentialVersion = types.StringValue(strings.TrimSpace(str(m.CredentialVersion) + " (" + why + ")"))
		}
	}
	m.Public = types.BoolValue(t.Public)
	m.TunnelID = types.StringValue(t.TunnelID)
	m.AccountID = nullStr(t.AccountID)
	m.State = types.StringValue(t.State)
	m.HostnamesState = nullStr(t.Config.State)
	m.TunnelTokenWO = types.StringNull()
	return nil
}

func (r *tunnelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m tunnelModel
	var tok types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tunnel_token_wo"), &tok)...)
	if resp.Diagnostics.HasError() {
		return
	}
	trust := newSealTrust(ctx, r.c, nil) // a new resource has pinned nothing: the server's key is pinned on first use
	err := r.put(ctx, &m, tok.ValueString(), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Starting the tunnel failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *tunnelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m tunnelModel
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
		fail(&resp.Diagnostics, "Reading the tunnel failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *tunnelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m tunnelModel
	var tok types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("tunnel_token_wo"), &tok)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The server's tunnel.set always takes the token: every change sends it again, sealed again.
	trust := newSealTrust(ctx, r.c, req.Private)
	err := r.put(ctx, &m, tok.ValueString(), trust)
	trust.finish(ctx, resp.Private, &resp.Diagnostics)
	if err != nil {
		fail(&resp.Diagnostics, "Changing the tunnel failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *tunnelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m tunnelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := networkServerChange(ctx, r.c, client.OpDeleteNetworkTunnel, m.ServerID.ValueString(), nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Stopping the tunnel failed", err)
	}
}

func (r *tunnelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !agentRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a server id (agt_…), got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
