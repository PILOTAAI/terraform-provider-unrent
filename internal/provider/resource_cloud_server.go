package provider

// P22 E (docs/terraform-v2.md §3.E): unrent_server, a server Unrent creates at a cloud through an
// unrent_cloud_connection (Servers → Create on <provider> in the console): location, server type and image from the
// vendor's live lists, checked at plan time, where the plan also shows the vendor's monthly list price. The server boots
// with a firewall (Locked down unless asked) and a one-time enrolment token bound to its address, and joins on its own;
// create waits until it is connected (job_timeout).
//
// Deleting it is a destructive action under a passkey, as in the console: the provider asks (deleteCloudServer answers
// 202 deletion_pending with the canonical request's digest and the page), prints where to approve it and waits
// (approval_timeout), then follows the deletion at the vendor (job_timeout). It never approves: no API route does, and a
// token cannot. Not a job, so it is not part of the run's change set (§4): one passkey per server.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	cloudServerIDRe   = regexpMust(`^psv_[0-9a-f]{20}$`)
	cloudServerNameRe = regexpMust(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	cloudServerPickRe = regexpMust(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,79}$`)
)

// cloudServerAPI is the CloudServer component.
type cloudServerAPI struct {
	ID            string  `json:"id"`
	Provider      string  `json:"provider"`
	ConnectionID  string  `json:"connection_id"`
	Name          string  `json:"name"`
	Location      string  `json:"location"`
	ServerType    string  `json:"server_type"`
	AzureNVMeZone *string `json:"azure_nvme_zone"`
	Image         string  `json:"image"`
	Status        string  `json:"status"`
	Error         *string `json:"error"`
	ProviderID    *string `json:"provider_id"`
	IPv4          *string `json:"ipv4"`
	IPv6          *string `json:"ipv6"`
	AgentID       *string `json:"agent_id"`
	Inbound       *struct {
		Web     string   `json:"web"`
		SSH     string   `json:"ssh"`
		SSHFrom []string `json:"ssh_from"`
	} `json:"inbound"`
}

type cloudServerOut struct {
	Server cloudServerAPI `json:"server"`
}

// cloudServerDeleteOut is deleteCloudServer's answer: the server (200) or the pending deletion (202).
type cloudServerDeleteOut struct {
	client.CloudServerDeletion
	Server *cloudServerAPI `json:"server"`
}

// cloudOptionsAPI is the CloudOptions component (the fields the plan reads).
type cloudOptionsAPI struct {
	Currency  string `json:"currency"`
	Locations []struct {
		Name string `json:"name"`
	} `json:"locations"`
	ServerTypes []struct {
		Name           string            `json:"name"`
		Locations      []string          `json:"locations"`
		Prices         map[string]string `json:"prices"`
		AzureNVMeZones []string          `json:"azure_nvme_zones"`
	} `json:"server_types"`
	Images []struct {
		Name string `json:"name"`
	} `json:"images"`
}

type cloudServerResource struct{ base }

func newCloudServerResource() resource.Resource { return &cloudServerResource{} }

type cloudServerModel struct {
	ID            types.String `tfsdk:"id"`
	ConnectionID  types.String `tfsdk:"connection_id"`
	Name          types.String `tfsdk:"name"`
	Location      types.String `tfsdk:"location"`
	ServerType    types.String `tfsdk:"server_type"`
	AzureNVMeZone types.String `tfsdk:"azure_nvme_zone"`
	Image         types.String `tfsdk:"image"`
	SSHPublicKey  types.String `tfsdk:"ssh_public_key"`
	SSH           types.String `tfsdk:"ssh"`
	SSHFrom       types.List   `tfsdk:"ssh_from"`
	Web           types.String `tfsdk:"web"`
	Cloud         types.String `tfsdk:"cloud"`
	Status        types.String `tfsdk:"status"`
	AgentID       types.String `tfsdk:"agent_id"`
	IPv4          types.String `tfsdk:"ipv4"`
	IPv6          types.String `tfsdk:"ipv6"`
	CloudID       types.String `tfsdk:"cloud_server_id"`
	MonthlyPrice  types.String `tfsdk:"monthly_price"`
	Currency      types.String `tfsdk:"currency"`
}

func (r *cloudServerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (r *cloudServerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	pick := []validator.String{stringvalidator.RegexMatches(cloudServerPickRe, "a name from the cloud's list")}
	computed := func(d string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: d, PlanModifiers: keep}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A server Unrent creates at a cloud through an `unrent_cloud_connection`. The plan checks `location`, `server_type` and `image` against the cloud's live lists and shows the monthly list price (`monthly_price`, `currency`, and a plan warning). It boots with a firewall (Locked down: SSH off and the web open, unless set) and a one-time enrolment token bound to its address, joins on its own, and create waits until it is connected (`job_timeout`). Deleting it waits for an approver's passkey in the console, as there (`approval_timeout`): the provider prints the page and the digest the passkey signs and never approves. A server that failed with nothing at the cloud is dismissed without one. Changing the name, location, image or connection is a new server; the server type is changed with the console's passkey-approved resize, the exposure in the console. Needs a developer.",
		Attributes: map[string]schema.Attribute{
			"id": computed("`psv_…`"),
			"connection_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The `unrent_cloud_connection` (`pcn_…`).", PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.RegexMatches(cloudConnectionIDRe, "a cloud connection id (pcn_…)")},
			},
			"name": schema.StringAttribute{
				Required: true, MarkdownDescription: "A hostname label (lowercase letters, digits, dashes).", PlanModifiers: replace,
				Validators: []validator.String{stringvalidator.RegexMatches(cloudServerNameRe, "a hostname label: lowercase letters, digits and dashes")},
			},
			"location":        schema.StringAttribute{Required: true, MarkdownDescription: "The region or location, e.g. `fsn1`.", PlanModifiers: replace, Validators: pick},
			"server_type":     schema.StringAttribute{Required: true, MarkdownDescription: "The size, e.g. `cx23`. Resize an existing server in the console (cost advisor, approved with a passkey), then set the new type here.", Validators: pick},
			"azure_nvme_zone": schema.StringAttribute{Optional: true, MarkdownDescription: "Azure availability zone for an explicitly zonal NVMe VM. For example, set `azure_nvme_zone = \"2\"` when the connection's catalogue offers zone 2 for the selected size and resource group region. Unrent verifies the image and VM placement before the server reaches `connected`. Changing this replaces the server.", PlanModifiers: replace, Validators: []validator.String{stringvalidator.OneOf("1", "2", "3")}},
			"image":           schema.StringAttribute{Required: true, MarkdownDescription: "The image, e.g. `ubuntu-24.04`.", PlanModifiers: replace, Validators: pick},
			"ssh_public_key": schema.StringAttribute{
				Optional: true, MarkdownDescription: "An OpenSSH public key line to install (Unrent never sets a password). Set when the server is created.",
				Validators: []validator.String{stringvalidator.LengthAtMost(16384)},
			},
			"ssh": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("off"),
				MarkdownDescription: "SSH when it is created: `off` (default), `from` (the addresses in `ssh_from`; needs `ssh_public_key`) or `tailscale`.",
				Validators:          []validator.String{stringvalidator.OneOf("off", "from", "tailscale")},
			},
			"ssh_from": schema.ListAttribute{Optional: true, ElementType: types.StringType, MarkdownDescription: "With `ssh = \"from\"`: up to 10 addresses or CIDRs."},
			"web": schema.StringAttribute{
				// The default stays public: existing configurations plan no change. on_demand is Unrent's default elsewhere.
				Optional: true, Computed: true, Default: stringdefault.StaticString("public"),
				MarkdownDescription: "Ports 80 and 443 when it is created: `public` (default here: always open), `on_demand` (open only while a service with a web address runs there, closed an hour after the last one leaves) or `closed` (served through a tunnel).",
				Validators:          []validator.String{stringvalidator.OneOf("public", "on_demand", "closed")},
			},
			"cloud":           computed("The connection's cloud, e.g. `hetzner`."),
			"status":          schema.StringAttribute{Computed: true, MarkdownDescription: "`creating`, `booting`, `installing`, `connected`, `failed` or `deleting`."},
			"agent_id":        schema.StringAttribute{Computed: true, MarkdownDescription: "The server's id in Unrent once it joined (`agt_…`), for `agent_id`/`server_id` of other resources."},
			"ipv4":            schema.StringAttribute{Computed: true, MarkdownDescription: "Its public IPv4 address."},
			"ipv6":            schema.StringAttribute{Computed: true, MarkdownDescription: "Its public IPv6 address or network."},
			"cloud_server_id": schema.StringAttribute{Computed: true, MarkdownDescription: "The server's id at the cloud."},
			"monthly_price":   computed("The cloud's monthly list price of `server_type` in `location` when it was planned (from the connection's live price list)."),
			"currency":        computed("`EUR` or `USD`."),
		},
	}
}

func (r *cloudServerResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m cloudServerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(m.SSH) && m.SSH.ValueString() == "from" {
		if m.SSHPublicKey.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("ssh_public_key"), "SSH from your address needs a key", "Set ssh_public_key: Unrent never sets a password.")
		}
		if m.SSHFrom.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("ssh_from"), "SSH from where?", "Set ssh_from to the addresses SSH is open to.")
		}
	} else if known(m.SSH) && known(m.SSHFrom) {
		// Unknown values (a module's variables while it is validated) are checked again once they are known.
		resp.Diagnostics.AddAttributeError(path.Root("ssh_from"), "ssh_from without ssh = \"from\"", "Set ssh = \"from\", or remove ssh_from.")
	}
}

func (r *cloudServerResource) options(ctx context.Context, conn, serverType string) (*cloudOptionsAPI, error) {
	var o cloudOptionsAPI
	params := client.Params{"cloudconnection": conn}
	query := url.Values{"server_type": {serverType}}
	err := r.c.Get(ctx, client.OpGetCloudConnectionOptions, params, query, &o)
	var apiErr *client.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && apiErr.Message == "unknown query parameter server_type" {
		// Older control planes serve the whole catalogue. Other refusals retain their original meaning.
		err = r.c.Get(ctx, client.OpGetCloudConnectionOptions, params, nil, &o)
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// cloudServerPrice checks the choice against the live lists and returns its monthly price ("" when not listed).
func cloudServerPrice(o *cloudOptionsAPI, location, typ, image, azureNVMeZone string, diags *diag.Diagnostics) string {
	found := false
	for _, l := range o.Locations {
		found = found || l.Name == location
	}
	if !found {
		diags.AddAttributeError(path.Root("location"), "Unknown location", fmt.Sprintf("The cloud offers no location %q (see the connection's options).", location))
	}
	img := false
	for _, i := range o.Images {
		img = img || i.Name == image
	}
	if !img {
		diags.AddAttributeError(path.Root("image"), "Unknown image", fmt.Sprintf("The cloud offers no image %q.", image))
	}
	for _, t := range o.ServerTypes {
		if t.Name != typ {
			continue
		}
		in := false
		for _, l := range t.Locations {
			in = in || l == location
		}
		if found && !in {
			diags.AddAttributeError(path.Root("server_type"), "Not offered there", fmt.Sprintf("%s is not available in %s.", typ, location))
		}
		if azureNVMeZone != "" && !slices.Contains(t.AzureNVMeZones, azureNVMeZone) {
			diags.AddAttributeError(path.Root("azure_nvme_zone"), "Azure NVMe zone unavailable", fmt.Sprintf("%s does not offer NVMe in zone %s in %s.", typ, azureNVMeZone, location))
		}
		return t.Prices[location]
	}
	diags.AddAttributeError(path.Root("server_type"), "Unknown server type", fmt.Sprintf("The cloud offers no server type %q.", typ))
	return ""
}

func (r *cloudServerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		if !req.State.Raw.IsNull() {
			resp.Diagnostics.AddWarning("Deleting a server waits for a passkey", "Destroying an unrent_server asks to delete it at the cloud: an approver confirms with a passkey in the console (Servers page), then its agent is revoked and the server and its firewall are deleted. The provider waits up to approval_timeout and never approves.")
		}
		return
	}
	var plan cloudServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !req.State.Raw.IsNull() {
		var st cloudServerModel
		resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
		if len(resp.RequiresReplace) > 0 || !plan.ConnectionID.Equal(st.ConnectionID) || !plan.Name.Equal(st.Name) || !plan.Location.Equal(st.Location) || !plan.Image.Equal(st.Image) {
			return // a new server: priced on its create
		}
		if known(plan.ServerType) && !plan.ServerType.Equal(st.ServerType) {
			resp.Diagnostics.AddAttributeError(path.Root("server_type"), "Resize in the console",
				fmt.Sprintf("The server is %s. A resize shuts it down and is approved with a passkey: ask for it in the console's cost advisor, then set server_type = %q here (or keep %q).", st.ServerType.ValueString(), plan.ServerType.ValueString(), st.ServerType.ValueString()))
		}
		// After an import the key is unknown (the API says only whether one was installed): the configuration's is kept.
		if (!st.SSHPublicKey.IsNull() && !plan.SSHPublicKey.Equal(st.SSHPublicKey)) || !plan.SSH.Equal(st.SSH) || !plan.SSHFrom.Equal(st.SSHFrom) || !plan.Web.Equal(st.Web) {
			resp.Diagnostics.AddError("Set when the server is created", "ssh_public_key, ssh, ssh_from and web are the server's exposure at creation. Change an existing server's exposure in the console (Access): it is a policy job approved with a passkey. Keep the values it was created with.")
		}
		return
	}
	if r.c == nil || !known(plan.ConnectionID) || !known(plan.ServerType) || !known(plan.Location) || !known(plan.Image) {
		return // the price is known once the connection exists
	}
	o, err := r.options(ctx, plan.ConnectionID.ValueString(), plan.ServerType.ValueString())
	if err != nil {
		resp.Diagnostics.AddWarning("No price in this plan", "The cloud's live options could not be read, so the location, server type and image are checked when the server is created: "+err.Error())
		return
	}
	price := cloudServerPrice(o, plan.Location.ValueString(), plan.ServerType.ValueString(), plan.Image.ValueString(), plan.AzureNVMeZone.ValueString(), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	cur := o.Currency
	if cur == "" {
		cur = "EUR"
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("currency"), cur)...)
	if price == "" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("monthly_price"), types.StringNull())...)
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("monthly_price"), price)...)
	resp.Diagnostics.AddWarning(fmt.Sprintf("Server type list price is %s %s a month", price, cur),
		fmt.Sprintf("The cloud lists %s (%s in %s) at %s %s a month. Additional provider charges can include disks, public IPs, traffic, backups and taxes.", plan.Name.ValueString(), plan.ServerType.ValueString(), plan.Location.ValueString(), price, cur))
}

func (r *cloudServerResource) set(m *cloudServerModel, s *cloudServerAPI) {
	m.ID = types.StringValue(s.ID)
	m.ConnectionID = types.StringValue(s.ConnectionID)
	m.Name = types.StringValue(s.Name)
	m.Location = types.StringValue(s.Location)
	m.ServerType = types.StringValue(s.ServerType)
	m.AzureNVMeZone = nullStr(s.AzureNVMeZone)
	m.Image = types.StringValue(s.Image)
	m.Cloud = types.StringValue(s.Provider)
	m.Status = types.StringValue(s.Status)
	m.AgentID = nullStr(s.AgentID)
	m.IPv4 = nullStr(s.IPv4)
	m.IPv6 = nullStr(s.IPv6)
	m.CloudID = nullStr(s.ProviderID)
}

func (r *cloudServerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m cloudServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k := make([]byte, 16)
	_, _ = rand.Read(k)
	body := map[string]any{
		"connection_id": m.ConnectionID.ValueString(), "name": m.Name.ValueString(), "location": m.Location.ValueString(), "server_type": m.ServerType.ValueString(),
		"image": m.Image.ValueString(), "ssh": m.SSH.ValueString(), "web": m.Web.ValueString(), "idempotency_key": "tf-" + hex.EncodeToString(k),
	}
	if known(m.SSHPublicKey) {
		body["ssh_public_key"] = m.SSHPublicKey.ValueString()
	}
	if known(m.AzureNVMeZone) {
		body["azure_nvme_zone"] = m.AzureNVMeZone.ValueString()
	}
	if known(m.SSHFrom) {
		var from []string
		resp.Diagnostics.Append(m.SSHFrom.ElementsAs(ctx, &from, false)...)
		body["ssh_from"] = from
	}
	if m.MonthlyPrice.IsUnknown() || m.Currency.IsUnknown() {
		// Planned before the connection existed: the price as of now.
		m.MonthlyPrice, m.Currency = types.StringNull(), types.StringNull()
		if o, err := r.options(ctx, m.ConnectionID.ValueString(), m.ServerType.ValueString()); err == nil {
			var d diag.Diagnostics
			if p := cloudServerPrice(o, m.Location.ValueString(), m.ServerType.ValueString(), m.Image.ValueString(), m.AzureNVMeZone.ValueString(), &d); p != "" {
				m.MonthlyPrice = types.StringValue(p)
			}
			m.Currency = types.StringValue(firstSet(o.Currency, "EUR"))
		}
	}
	var out cloudServerOut
	if _, err := r.c.Do(ctx, client.OpCreateCloudServer, nil, body, &out); err != nil {
		fail(&resp.Diagnostics, "Creating the server failed", err)
		return
	}
	r.set(&m, &out.Server)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	// Wait until it joined (or failed); the state already holds it, so nothing is lost if the wait ends early.
	s := out.Server
	for i := 0; s.Status != "connected" && s.Status != "failed"; i++ {
		if err := r.c.Tick(ctx, i); err != nil {
			resp.Diagnostics.AddWarning("The server is still "+s.Status, fmt.Sprintf("%s did not connect within job_timeout; Unrent keeps going and the next plan reads its progress.", s.ID))
			return
		}
		var cur cloudServerOut
		if err := r.c.Get(ctx, client.OpGetCloudServer, client.Params{"cloudserver": s.ID}, nil, &cur); err != nil {
			fail(&resp.Diagnostics, "Following the new server failed", err)
			return
		}
		s = cur.Server
		r.set(&m, &s)
		resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	}
	if s.Status == "failed" {
		msg := "the cloud refused it"
		if s.Error != nil {
			msg = *s.Error
		}
		resp.Diagnostics.AddError("The server failed", fmt.Sprintf("%s: %s. Apply again to replace it (a server with nothing at the cloud is dismissed without a passkey).", s.ID, msg))
	}
}

func (r *cloudServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m cloudServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out cloudServerOut
	err := r.c.Get(ctx, client.OpGetCloudServer, client.Params{"cloudserver": m.ID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the server failed", err)
		return
	}
	r.set(&m, &out.Server)
	// After an import: the exposure the server was created with.
	if in := out.Server.Inbound; in != nil && m.SSH.IsNull() && m.Web.IsNull() {
		m.SSH, m.Web = types.StringValue(in.SSH), types.StringValue(in.Web)
		if len(in.SSHFrom) > 0 {
			l, d := types.ListValueFrom(ctx, types.StringType, in.SSHFrom)
			resp.Diagnostics.Append(d...)
			m.SSHFrom = l
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update has nothing to send: every change is a new server or refused at plan time.
func (r *cloudServerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, st cloudServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	m.Status, m.AgentID, m.IPv4, m.IPv6, m.CloudID = st.Status, st.AgentID, st.IPv4, st.IPv6, st.CloudID
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cloudServerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m cloudServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	var out cloudServerDeleteOut
	_, err := r.c.Do(ctx, client.OpDeleteCloudServer, client.Params{"cloudserver": id}, nil, &out)
	if client.IsNotFound(err) {
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Deleting the server failed", err)
		return
	}
	switch {
	case out.Status == "deletion_pending":
		err = r.c.WaitCloudServerGone(ctx, id, &out.CloudServerDeletion)
	case out.Server != nil && out.Server.Status == "deleting":
		err = r.c.WaitCloudServerGone(ctx, id, nil)
	}
	var ae *client.CloudServerApprovalError
	if errors.As(err, &ae) {
		resp.Diagnostics.AddError("Approval required: deleting the server", ae.Error())
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Deleting the server failed", err)
	}
}

func (r *cloudServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !cloudServerIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected psv_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
