package provider

// P22 D: network (docs/terraform-v2.md §3.D): unrent_ingress — who holds ports 80 and 443 on a server
// (docs/proxy-drivers.md §3.2), as Networking → Servers → Ingress sets it: Unrent's Caddy (the default), Traefik, or
// external (the team's own proxy forwards the server's hostnames to Unrent's ingress on a loopback port, or from a
// Docker network, and holds TLS). Every change is a policy job (ingress.mode.set): the provider prints the approval
// page and waits for approvers' passkeys, and never approves. Destroying it gives 80/443 back to Caddy (the same job),
// unless the server is on Caddy already.

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

// apps/control/src/networking-do.ts DOCKER_NETWORK and RESERVED_NETWORK.
var (
	ingressNetworkRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	ingressReservedRe = regexp.MustCompile(`^(unrent|bridge$|host$|none$)`)
	ingressListenRe   = regexp.MustCompile(`^127\.0\.0\.1:([0-9]{4,5})$`)
)

type ingressResource struct{ base }

func newIngressResource() resource.Resource { return &ingressResource{} }

type ingressModel struct {
	ID           types.String `tfsdk:"id"`
	ServerID     types.String `tfsdk:"server_id"`
	Mode         types.String `tfsdk:"mode"`
	ListenPort   types.Int64  `tfsdk:"listen_port"`
	Network      types.String `tfsdk:"network"`
	Acknowledged types.Bool   `tfsdk:"acknowledged"`
	Driver       types.String `tfsdk:"driver"`
	Hostnames    types.List   `tfsdk:"hostnames"`
}

func (r *ingressResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ingress"
}

func (r *ingressResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Who holds ports 80 and 443 on a server: `caddy` (Unrent's ingress, the default), `traefik`, or `external` — your own proxy forwards the server's hostnames (`hostnames`) to Unrent's ingress on `127.0.0.1:<listen_port>` (or, from the Docker network `network`, to `http://unrent-ingress:80`) and terminates TLS itself; Unrent then stops publishing 80/443 and issuing certificates there. Every change is a policy job: the provider prints the approval page and waits for approvers' passkeys. Needs an org admin. Destroying it gives 80/443 back to Caddy (a policy job too).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The server id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()},
				MarkdownDescription: "The server (`agt_…`, see the `unrent_servers` data source).",
			},
			"mode": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("caddy", "traefik", "external")}, MarkdownDescription: "`caddy`, `traefik` or `external`."},
			"listen_port": schema.Int64Attribute{
				Optional: true, Computed: true, Validators: []validator.Int64{int64validator.Between(1024, 65535)},
				MarkdownDescription: "`external`: the loopback port your proxy forwards to (default 8480; not one of the server's public ports).",
			},
			"network": schema.StringAttribute{
				Optional: true, Validators: []validator.String{stringvalidator.RegexMatches(ingressNetworkRe, "a Docker network name")},
				MarkdownDescription: "`external`: the Docker network your proxy runs on (it then reaches the ingress as `http://unrent-ingress:80`).",
			},
			"acknowledged": schema.BoolAttribute{Optional: true, MarkdownDescription: "`external`: set `true` to confirm your proxy holds 80/443 and TLS for the server's hostnames, as the console asks."},
			"driver":       schema.StringAttribute{Computed: true, MarkdownDescription: "The proxy Unrent runs on the server (`caddy` or `traefik`)."},
			"hostnames":    schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "The hostnames the server serves (what an external proxy must forward)."},
		},
	}
}

func (r *ingressResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m ingressModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Mode) {
		return
	}
	if m.Mode.ValueString() != "external" {
		if !m.ListenPort.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("listen_port"), "Only for external mode", "listen_port is the loopback port an external proxy forwards to")
		}
		if !m.Network.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("network"), "Only for external mode", "network is the Docker network an external proxy runs on")
		}
		return
	}
	if known(m.Network) && ingressReservedRe.MatchString(m.Network.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("network"), "Reserved network", m.Network.ValueString()+" is one of Unrent's or Docker's own networks: name the network your proxy runs on")
	}
	if !m.Acknowledged.IsUnknown() && !m.Acknowledged.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("acknowledged"), "External mode needs acknowledged = true", "Your proxy must forward this server's hostnames from ports 80 and 443 and terminate TLS itself: Unrent's ingress stops publishing 80 and 443 and stops issuing certificates on this server. Confirm with acknowledged = true.")
	}
}

func (r *ingressResource) set(ctx context.Context, agent string, mode string, m *ingressModel) error {
	body := map[string]any{"mode": mode}
	if mode == "external" && m != nil {
		if known(m.ListenPort) {
			body["listen_port"] = m.ListenPort.ValueInt64()
		}
		if known(m.Network) {
			body["network"] = m.Network.ValueString()
		}
		body["acknowledged"] = m.Acknowledged.ValueBool()
	}
	return networkServerChange(ctx, r.c, client.OpSetNetworkIngress, agent, body)
}

func (r *ingressResource) refresh(ctx context.Context, m *ingressModel) error {
	s, err := networkServerGet(ctx, r.c, m.ServerID.ValueString())
	if err != nil {
		return err
	}
	in := s.Ingress
	m.ID = types.StringValue(s.AgentID)
	m.Mode = types.StringValue(in.Mode)
	m.Driver = types.StringValue(in.Driver)
	m.ListenPort = types.Int64Null()
	m.Network = types.StringNull()
	if in.Mode == "external" {
		if in.Listen != nil {
			if mm := ingressListenRe.FindStringSubmatch(*in.Listen); mm != nil {
				n, _ := strconv.ParseInt(mm[1], 10, 64)
				m.ListenPort = types.Int64Value(n)
			}
		}
		if in.Network != nil && strings.TrimSpace(*in.Network) != "" {
			m.Network = types.StringValue(*in.Network)
		}
		if m.Acknowledged.IsNull() {
			m.Acknowledged = types.BoolValue(true) // imported: confirmed where it was switched
		}
	}
	m.Hostnames = stringList(append([]string{}, in.Hostnames...))
	return nil
}

func (r *ingressResource) apply(ctx context.Context, m *ingressModel) error {
	if err := r.set(ctx, m.ServerID.ValueString(), m.Mode.ValueString(), m); err != nil {
		return err
	}
	return r.refresh(ctx, m)
}

func (r *ingressResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ingressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Already as configured (Caddy, the default): nothing to approve.
	if s, err := networkServerGet(ctx, r.c, m.ServerID.ValueString()); err != nil {
		fail(&resp.Diagnostics, "Reading the server's ingress failed", err)
		return
	} else if s.Ingress.Mode != m.Mode.ValueString() || m.Mode.ValueString() == "external" {
		if err := r.set(ctx, m.ServerID.ValueString(), m.Mode.ValueString(), &m); err != nil {
			fail(&resp.Diagnostics, "Setting the ingress mode failed", err)
			return
		}
	}
	if err := r.refresh(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Reading the server's ingress failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ingressResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ingressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.refresh(ctx, &m)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the server's ingress failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ingressResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m ingressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the ingress mode failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ingressResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ingressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := networkServerGet(ctx, r.c, m.ServerID.ValueString())
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the server's ingress failed", err)
		return
	}
	if s.Ingress.Mode == "caddy" {
		return
	}
	if err := r.set(ctx, m.ServerID.ValueString(), "caddy", nil); err != nil {
		fail(&resp.Diagnostics, "Giving 80/443 back to Caddy failed", err)
	}
}

func (r *ingressResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !agentRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a server id (agt_…), got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
