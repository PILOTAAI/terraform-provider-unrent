package provider

// P22 E (docs/terraform-v2.md §3.E): the ephemeral unrent_enrollment_token, for servers Unrent did not create (an
// hcloud_server or aws_instance of the customer's own provider). Each open asks the API for a one-time manage-mode
// token and the installer line with it: it works once, within 15 minutes, and with `ip` only from that address.
// Ephemeral resources (Terraform 1.10+, OpenTofu 1.11+) are never written to the plan or the state. The server it
// enrolls JOINS PENDING: it gets read-only inventory jobs only until an admin confirms it with their own passkey in the
// console (Servers → Waiting for confirmation); nothing here, and no token, can confirm it.

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var (
	_ ephemeral.EphemeralResource              = (*enrollmentTokenEphemeral)(nil)
	_ ephemeral.EphemeralResourceWithConfigure = (*enrollmentTokenEphemeral)(nil)
)

type enrollmentTokenEphemeral struct{ base }

func newEnrollmentTokenEphemeral() ephemeral.EphemeralResource { return &enrollmentTokenEphemeral{} }

type enrollmentTokenModel struct {
	IP             types.String `tfsdk:"ip"`
	Token          types.String `tfsdk:"token"`
	InstallCommand types.String `tfsdk:"install_command"`
	UserData       types.String `tfsdk:"user_data"`
	ExpiresAt      types.String `tfsdk:"expires_at"`
	BoundIP        types.String `tfsdk:"bound_ip"`
	Confirm        types.String `tfsdk:"confirm"`
}

// enrollmentTokenAPI is createServerSettingsEnrollmentToken's answer (component EnrollmentToken).
type enrollmentTokenAPI struct {
	ID             string  `json:"id"` // P22 gaps: enrollment-token (the managed resource names its token by it)
	Token          string  `json:"token"`
	InstallCommand string  `json:"install_command"`
	ExpiresAt      string  `json:"expires_at"`
	BoundIP        *string `json:"bound_ip"`
	SingleUse      bool    `json:"single_use"`
	Confirm        string  `json:"confirm"`
}

func (e *enrollmentTokenEphemeral) Metadata(_ context.Context, req ephemeral.MetadataRequest, resp *ephemeral.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_enrollment_token"
}

func (e *enrollmentTokenEphemeral) Configure(_ context.Context, req ephemeral.ConfigureRequest, resp *ephemeral.ConfigureResponse) {
	e.configure(req.ProviderData, &resp.Diagnostics)
}

func (e *enrollmentTokenEphemeral) Schema(_ context.Context, _ ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A one-time enrollment token for a server Unrent did not create, with the installer line and a cloud-init script that runs it. It is never stored: an ephemeral resource (Terraform 1.10+, OpenTofu 1.11+) is opened on every plan and apply and is never in the plan or the state. The token works **once, within 15 minutes**, in manage mode, and with `ip` only from that address. **The server joins pending**: it gets read-only inventory jobs only until an admin confirms it with their own passkey in the console (Servers → Waiting for confirmation); no token can confirm it. Use it where Terraform and OpenTofu accept an ephemeral value: a `remote-exec` provisioner (with its `connection`), a write-only argument, or another provider's configuration. An ordinary argument such as `user_data` of `hcloud_server` or `aws_instance` is stored in that resource's state, so both engines refuse an ephemeral value there: run `install_command` over SSH from a provisioner instead (see the example), or use the managed `unrent_enrollment_token` resource, which keeps a one-time token in the state for exactly that. Each open makes a new token, so every plan and apply does; unused ones expire, and at most 20 may be open at once. Needs an org admin, and the organisation needs an approver with a passkey.",
		Attributes: map[string]schema.Attribute{
			"ip": schema.StringAttribute{Optional: true, MarkdownDescription: "The public IPv4 or IPv6 address the server connects to Unrent from: the token then works only from it (IPv6: its /64).",
				Validators: []validator.String{stringvalidator.RegexMatches(regexpMust(`^[0-9A-Fa-f.:]{2,45}$`), "an IPv4 or IPv6 address")}},
			"token":           schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The token (`unr_enr_…`)."},
			"install_command": schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "The documented installer line with the token: run it as root on the server."},
			"user_data":       schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "A cloud-init shell script that runs the installer at first boot."},
			"expires_at":      schema.StringAttribute{Computed: true, MarkdownDescription: "When the token stops working unused (RFC 3339)."},
			"bound_ip":        schema.StringAttribute{Computed: true, MarkdownDescription: "The address or /64 the token works from; null: any."},
			"confirm":         schema.StringAttribute{Computed: true, MarkdownDescription: "Where an admin confirms the server with their passkey once it joined."},
		},
	}
}

func (e *enrollmentTokenEphemeral) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var m enrollmentTokenModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if e.c == nil {
		resp.Diagnostics.AddError("Provider not configured", "unrent_enrollment_token needs a configured provider")
		return
	}
	body := map[string]any{}
	if s := str(m.IP); s != "" {
		body["ip"] = s
	}
	var out enrollmentTokenAPI
	if _, err := e.c.Do(ctx, client.OpCreateServerSettingsEnrollmentToken, nil, body, &out); err != nil {
		fail(&resp.Diagnostics, "Creating an enrollment token failed", err)
		return
	}
	if out.Token == "" || out.InstallCommand == "" || !out.SingleUse {
		resp.Diagnostics.AddError("Creating an enrollment token failed", "the API answered without a one-time token")
		return
	}
	m.Token = types.StringValue(out.Token)
	m.InstallCommand = types.StringValue(out.InstallCommand)
	m.UserData = types.StringValue(enrollmentTokenUserData(out.InstallCommand))
	m.ExpiresAt = types.StringValue(out.ExpiresAt)
	m.BoundIP = nullStr(out.BoundIP)
	m.Confirm = types.StringValue(out.Confirm)
	resp.Diagnostics.Append(resp.Result.Set(ctx, &m)...)
}
