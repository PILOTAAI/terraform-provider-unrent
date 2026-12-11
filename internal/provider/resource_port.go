package provider

// P22 D: network (docs/terraform-v2.md §3.D): unrent_port — a server's public TCP/UDP ports, as Networking → Servers →
// Public ports sets them (docs/networking.md §6). The server takes its ports as one set (policy.ports.set), so one
// resource owns a server's whole set: a port added in the console shows as drift and is removed on apply. Every change
// is a policy job: the provider prints the approval page and waits for approvers' passkeys, and never approves; the
// agent checks the set again. Destroying it closes every port (the same policy job, with an empty set).

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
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

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var portEntryType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"port": types.Int64Type, "port_end": types.Int64Type, "protocol": types.StringType, "environment": types.StringType,
	"service": types.StringType, "target_port": types.Int64Type, "allow_from": types.SetType{ElemType: types.StringType},
	"idle_timeout_s": types.Int64Type, "proxy_protocol": types.StringType,
}}

type portResource struct{ base }

func newPortResource() resource.Resource { return &portResource{} }

type portModel struct {
	ID           types.String `tfsdk:"id"`
	ServerID     types.String `tfsdk:"server_id"`
	Ports        types.Set    `tfsdk:"ports"`
	Acknowledged types.Bool   `tfsdk:"acknowledged"`
}

type portEntryModel struct {
	Port        types.Int64  `tfsdk:"port"`
	PortEnd     types.Int64  `tfsdk:"port_end"`
	Protocol    types.String `tfsdk:"protocol"`
	Environment types.String `tfsdk:"environment"`
	Service     types.String `tfsdk:"service"`
	TargetPort  types.Int64  `tfsdk:"target_port"`
	AllowFrom   types.Set    `tfsdk:"allow_from"`
	IdleTimeout types.Int64  `tfsdk:"idle_timeout_s"`
	ProxyProto  types.String `tfsdk:"proxy_protocol"`
}

func (r *portResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_port"
}

func (r *portResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A server's public TCP/UDP ports (anything that is not HTTP through the ingress: a game server, MQTT, SIP). Each port or range reaches a service on that server, from anywhere or only from `allow_from` networks. The resource owns the server's whole set: a port added in the console shows as drift and is removed on apply. Every change is a policy job: the provider prints the approval page and waits for approvers' passkeys (one per run with change sets); the server's agent checks the set again. 22, 80 and 443, the WireGuard mesh's ports and databases are never published (a database has its own external access on `unrent_database`). Needs an org admin. Destroying it closes every port (a policy job too).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The server id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"server_id": schema.StringAttribute{
				Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{agentValidator()},
				MarkdownDescription: "The server (`agt_…`, see the `unrent_servers` data source).",
			},
			"ports": schema.SetNestedAttribute{
				Required: true, Validators: []validator.Set{setvalidator.SizeAtMost(20)},
				MarkdownDescription: "The public ports (at most 20 entries and 200 ports, counting every port of a range). An empty set closes them all.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"port":        schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 65535), int64validator.NoneOf(22, 80, 443)}, MarkdownDescription: "The public port (22, 80 and 443 are reserved)."},
					"port_end":    schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.Between(2, 65535)}, MarkdownDescription: "The last port of a range (at most 100 ports); the service's ports follow from `target_port`."},
					"protocol":    schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("tcp", "udp")}, MarkdownDescription: "`tcp` or `udp`."},
					"environment": schema.StringAttribute{Required: true, Validators: []validator.String{envValidator()}, MarkdownDescription: "The environment of the service it reaches."},
					"service":     schema.StringAttribute{Required: true, Validators: []validator.String{nameValidator()}, MarkdownDescription: "The service it reaches (it must run on this server)."},
					"target_port": schema.Int64Attribute{Required: true, Validators: []validator.Int64{int64validator.Between(1, 65535)}, MarkdownDescription: "The service's port (the first one, for a range)."},
					"allow_from": schema.SetAttribute{
						Optional: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.SizeBetween(1, 20)},
						MarkdownDescription: "Source networks (CIDR, IPv4 or IPv6) that may connect. Unset: anywhere.",
					},
					"idle_timeout_s": schema.Int64Attribute{
						Optional: true, Validators: []validator.Int64{int64validator.Between(10, 86400)},
						MarkdownDescription: "Seconds without data before the forwarder closes a connection (TCP: 60–86400, unset 600) or forgets a client's UDP session (10–3600, unset 60). Long-lived device sessions (GPS trackers, MQTT) need more than the default.",
					},
					"proxy_protocol": schema.StringAttribute{
						Optional: true, Validators: []validator.String{stringvalidator.OneOf("v1")},
						MarkdownDescription: "`v1`: the service receives a PROXY protocol v1 header carrying the client's address and port (TCP only; the forwarder cannot send v2). Unset: none.",
					},
				}},
			},
			"acknowledged": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "Set `true` to confirm these ports are reachable from the internet (from anywhere unless `allow_from` lists networks), as the console asks. Required with any port.",
			},
		},
	}
}

func (r *portResource) entries(ctx context.Context, set types.Set) ([]portEntryModel, error) {
	var es []portEntryModel
	if !known(set) {
		return nil, nil
	}
	if d := set.ElementsAs(ctx, &es, false); d.HasError() {
		return nil, errorf("ports: %v", d)
	}
	return es, nil
}

func (r *portResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m portModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !known(m.Ports) {
		return
	}
	es, _ := r.entries(ctx, m.Ports)
	if len(es) > 0 && !m.Acknowledged.IsUnknown() && !m.Acknowledged.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("acknowledged"), "Public ports need acknowledged = true", "A public port is reachable from the internet (from anywhere unless allow_from lists networks). Confirm with acknowledged = true.")
	}
	for _, e := range es {
		if known(e.PortEnd) && known(e.Port) && e.PortEnd.ValueInt64() <= e.Port.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root("ports"), "Invalid range", fmt.Sprintf("port_end %d must be greater than port %d", e.PortEnd.ValueInt64(), e.Port.ValueInt64()))
		}
	}
}

func (r *portResource) body(ctx context.Context, es []portEntryModel) []map[string]any {
	out := []map[string]any{}
	for _, e := range es {
		p := map[string]any{"port": e.Port.ValueInt64(), "proto": e.Protocol.ValueString(), "env": e.Environment.ValueString(), "service": e.Service.ValueString(), "target_port": e.TargetPort.ValueInt64()}
		if known(e.PortEnd) {
			p["port_end"] = e.PortEnd.ValueInt64()
		}
		if known(e.AllowFrom) {
			var a []string
			e.AllowFrom.ElementsAs(ctx, &a, false)
			sort.Strings(a)
			p["allow_from"] = a
		}
		if known(e.IdleTimeout) {
			p["idle_timeout_s"] = e.IdleTimeout.ValueInt64()
		}
		if known(e.ProxyProto) {
			p["proxy_protocol"] = e.ProxyProto.ValueString()
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return fmt.Sprint(out[i]["port"], out[i]["proto"]) < fmt.Sprint(out[j]["port"], out[j]["proto"])
	})
	return out
}

func (r *portResource) put(ctx context.Context, m *portModel) error {
	es, err := r.entries(ctx, m.Ports)
	if err != nil {
		return err
	}
	// acknowledged confirms opening ports; closing them all (an empty set) confirms nothing new.
	body := map[string]any{"ports": r.body(ctx, es), "acknowledged": m.Acknowledged.ValueBool() || len(es) == 0}
	if err := networkServerChange(ctx, r.c, client.OpSetNetworkPorts, m.ServerID.ValueString(), body); err != nil {
		return err
	}
	return r.refresh(ctx, m)
}

func (r *portResource) refresh(ctx context.Context, m *portModel) error {
	s, err := networkServerGet(ctx, r.c, m.ServerID.ValueString())
	if err != nil {
		return err
	}
	m.ID = types.StringValue(s.AgentID)
	vals := []attr.Value{}
	for _, p := range s.Ports {
		allow := types.SetNull(types.StringType)
		if len(p.AllowFrom) > 0 {
			allow = stringsToSet(p.AllowFrom)
		}
		end := types.Int64Null()
		if p.PortEnd != nil {
			end = types.Int64Value(*p.PortEnd)
		}
		idle, proxy := types.Int64Null(), types.StringNull()
		if p.IdleTimeoutS != nil {
			idle = types.Int64Value(*p.IdleTimeoutS)
		}
		if p.ProxyProtocol == "v1" {
			proxy = types.StringValue(p.ProxyProtocol)
		}
		o, _ := types.ObjectValue(portEntryType.AttrTypes, map[string]attr.Value{
			"port": types.Int64Value(p.Port), "port_end": end, "protocol": types.StringValue(p.Proto), "environment": types.StringValue(p.Env),
			"service": types.StringValue(p.Service), "target_port": types.Int64Value(p.TargetPort), "allow_from": allow,
			"idle_timeout_s": idle, "proxy_protocol": proxy,
		})
		vals = append(vals, o)
	}
	m.Ports = types.SetValueMust(portEntryType, vals)
	if m.Acknowledged.IsNull() && len(s.Ports) > 0 {
		m.Acknowledged = types.BoolValue(true) // imported: the ports were confirmed where they were opened
	}
	return nil
}

func (r *portResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m portModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Setting the public ports failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *portResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m portModel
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
		fail(&resp.Diagnostics, "Reading the public ports failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *portResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m portModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &m); err != nil {
		fail(&resp.Diagnostics, "Changing the public ports failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *portResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m portModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := networkServerChange(ctx, r.c, client.OpSetNetworkPorts, m.ServerID.ValueString(), map[string]any{"ports": []any{}, "acknowledged": true})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Closing the public ports failed", err)
	}
}

func (r *portResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !agentRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected a server id (agt_…), got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
