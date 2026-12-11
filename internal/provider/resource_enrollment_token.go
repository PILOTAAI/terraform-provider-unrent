package provider

// P22 gaps: enrollment-token (docs/terraform-v2.md §8): the managed unrent_enrollment_token, for an ordinary argument
// such as hcloud_server.user_data or aws_instance.user_data. Both engines refuse an ephemeral value there (the argument
// is stored in that resource's state), so the ephemeral unrent_enrollment_token (ephemeral_enrollment_token.go) can only
// feed a provisioner or a write-only argument. This one is created once (createServerSettingsEnrollmentToken, the same
// one-time manage token) and keeps the token, the installer line and the cloud-init script in the state, as sensitive
// values, so the server's user_data stays the same from plan to plan.
//
// Why a token in the state is acceptable here: it works once, within 15 minutes, and with `ip` only from that address;
// the server it enrolls JOINS PENDING and gets read-only inventory jobs only until an admin confirms it with their own
// passkey in the console (nothing here, and no token, can confirm it); after use or expiry it is inert, and destroying or
// rotating the resource ends an unused one at once (deleteEnrollmentTokenStatus). Unrent itself keeps only its hash.
//
// Read never replaces it: a used or expired token is reported (state, used, expired, agent_id, join) but stays in the
// state as it is, or the server's user_data would change and the server be recreated. `rotate` (a map, like the
// keepers of random_*) replaces it explicitly. Import is refused: Unrent never returns a token again.

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var enrollmentTokenResourceIDRe = regexpMust(`^enr_[0-9a-f]{24}$`)

// enrollmentTokenResourceNow is the clock that marks an unused token expired when the API no longer knows it.
var enrollmentTokenResourceNow = time.Now

// enrollmentTokenStatusAPI is getEnrollmentTokenStatus's answer (component EnrollmentTokenStatus).
type enrollmentTokenStatusAPI struct {
	ID        string  `json:"id"`
	State     string  `json:"state"`
	Used      bool    `json:"used"`
	Expired   bool    `json:"expired"`
	ExpiresAt string  `json:"expires_at"`
	UsedAt    *string `json:"used_at"`
	BoundIP   *string `json:"bound_ip"`
	AgentID   *string `json:"agent_id"`
	Join      *string `json:"join"`
}

type enrollmentTokenResource struct{ base }

func newEnrollmentTokenResource() resource.Resource { return &enrollmentTokenResource{} }

type enrollmentTokenResourceModel struct {
	ID             types.String `tfsdk:"id"`
	IP             types.String `tfsdk:"ip"`
	Rotate         types.Map    `tfsdk:"rotate"`
	Token          types.String `tfsdk:"token"`
	InstallCommand types.String `tfsdk:"install_command"`
	UserData       types.String `tfsdk:"user_data"`
	ExpiresAt      types.String `tfsdk:"expires_at"`
	BoundIP        types.String `tfsdk:"bound_ip"`
	Confirm        types.String `tfsdk:"confirm"`
	State          types.String `tfsdk:"state"`
	Used           types.Bool   `tfsdk:"used"`
	Expired        types.Bool   `tfsdk:"expired"`
	UsedAt         types.String `tfsdk:"used_at"`
	AgentID        types.String `tfsdk:"agent_id"`
	Join           types.String `tfsdk:"join"`
}

func (r *enrollmentTokenResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_enrollment_token"
}

func (r *enrollmentTokenResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A one-time enrollment token kept in the state, for a server Unrent did not create whose cloud-init goes into an ordinary argument such as `user_data` of `hcloud_server` or `aws_instance` (both engines refuse an ephemeral value there). " +
			"It is created once, with the installer line and a cloud-init script that runs it (`user_data`), all three **sensitive values stored in the state**. " +
			"That is acceptable because the token works **once, within 15 minutes**, in manage mode, and with `ip` only from that address; **the server joins pending**: it gets read-only inventory jobs only until an admin confirms it with their own passkey in the console (Servers → Waiting for confirmation), which no token can do; after use or expiry the token is inert, and destroying or rotating this resource ends an unused one at once. Still, treat the state as secret, as always. " +
			"A refresh reports whether the token was used (`state`, `used`, `agent_id`, `join`) or expired but **never replaces it**, so the server's `user_data` and the server stay as they are; change `rotate` to get a new token (and a new server, through its `user_data`). " +
			"Prefer the ephemeral `unrent_enrollment_token`, never stored, wherever the cloud provider has a write-only user-data argument or a `remote-exec` provisioner can run the installer. " +
			"Cannot be imported (Unrent never returns a token again). Needs an org admin, and the organisation needs an approver with a passkey.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "`enr_…`: names the token (a prefix of its SHA-256), never the token."},
			"ip": schema.StringAttribute{
				Optional: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				MarkdownDescription: "The public IPv4 or IPv6 address the server connects to Unrent from: the token then works only from it (IPv6: its /64). Use a reserved address (e.g. `hcloud_primary_ip`) so it is known before the server.",
				Validators:          []validator.String{stringvalidator.RegexMatches(regexpMust(`^[0-9A-Fa-f.:]{2,45}$`), "an IPv4 or IPv6 address")},
			},
			"rotate": schema.MapAttribute{
				ElementType: types.StringType, Optional: true, PlanModifiers: []planmodifier.Map{mapplanmodifier.RequiresReplace()},
				MarkdownDescription: "Arbitrary values that, when changed, replace the token with a new one (like the `keepers` of `random_*`), e.g. `{ server = \"v2\" }`. Nothing else replaces it.",
			},
			"token":           schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep, MarkdownDescription: "The token (`unr_enr_…`), stored in the state."},
			"install_command": schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep, MarkdownDescription: "The documented installer line with the token: run it as root on the server."},
			"user_data":       schema.StringAttribute{Computed: true, Sensitive: true, PlanModifiers: keep, MarkdownDescription: "A cloud-init shell script that runs the installer at first boot: the server's `user_data`."},
			"expires_at":      schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "When the token stops working unused (RFC 3339): 15 minutes after it was created, so create the server in the same apply."},
			"bound_ip":        schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "The address or /64 the token works from; null: any."},
			"confirm":         schema.StringAttribute{Computed: true, PlanModifiers: keep, MarkdownDescription: "Where an admin confirms the server with their passkey once it joined."},
			"state":           schema.StringAttribute{Computed: true, MarkdownDescription: "`open`, `used` or `expired`, as of the last refresh. Informational: it never replaces the resource."},
			"used":            schema.BoolAttribute{Computed: true, MarkdownDescription: "A server enrolled with the token."},
			"expired":         schema.BoolAttribute{Computed: true, MarkdownDescription: "Unused and past `expires_at` (or ended): it can no longer enroll anything."},
			"used_at":         schema.StringAttribute{Computed: true, MarkdownDescription: "When a server enrolled with it (RFC 3339)."},
			"agent_id":        schema.StringAttribute{Computed: true, MarkdownDescription: "The server (`agt_…`) that enrolled with it."},
			"join":            schema.StringAttribute{Computed: true, MarkdownDescription: "That server's join: `pending` until an admin confirms it with their passkey in the console, then `confirmed` (or `dismissed`)."},
		},
	}
}

func (r *enrollmentTokenResource) setStatus(m *enrollmentTokenResourceModel, s *enrollmentTokenStatusAPI) {
	m.State = types.StringValue(s.State)
	m.Used = types.BoolValue(s.Used)
	m.Expired = types.BoolValue(s.Expired)
	m.UsedAt = nullStr(s.UsedAt)
	m.AgentID = nullStr(s.AgentID)
	m.Join = nullStr(s.Join)
}

func (r *enrollmentTokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m enrollmentTokenResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{}
	if s := str(m.IP); s != "" {
		body["ip"] = s
	}
	var out enrollmentTokenAPI
	if _, err := r.c.Do(ctx, client.OpCreateServerSettingsEnrollmentToken, nil, body, &out); err != nil {
		fail(&resp.Diagnostics, "Creating an enrollment token failed", err)
		return
	}
	if out.Token == "" || out.InstallCommand == "" || !out.SingleUse || !enrollmentTokenResourceIDRe.MatchString(out.ID) {
		resp.Diagnostics.AddError("Creating an enrollment token failed", "the API answered without a one-time token and its id")
		return
	}
	m.ID = types.StringValue(out.ID)
	m.Token = types.StringValue(out.Token)
	m.InstallCommand = types.StringValue(out.InstallCommand)
	m.UserData = types.StringValue(enrollmentTokenUserData(out.InstallCommand))
	m.ExpiresAt = types.StringValue(out.ExpiresAt)
	m.BoundIP = nullStr(out.BoundIP)
	m.Confirm = types.StringValue(out.Confirm)
	r.setStatus(&m, &enrollmentTokenStatusAPI{State: "open"})
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Read reports the token's state and never removes or replaces it (see above): a token the API no longer knows stays
// in the state as it is, expired once past expires_at.
func (r *enrollmentTokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m enrollmentTokenResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out enrollmentTokenStatusAPI
	err := r.c.Get(ctx, client.OpGetEnrollmentTokenStatus, client.Params{"enrtoken": m.ID.ValueString()}, nil, &out)
	switch {
	case client.IsNotFound(err):
		if exp, perr := time.Parse(time.RFC3339, m.ExpiresAt.ValueString()); perr == nil && !m.Used.ValueBool() && enrollmentTokenResourceNow().After(exp) {
			m.State, m.Expired = types.StringValue("expired"), types.BoolValue(true)
		}
	case err != nil:
		fail(&resp.Diagnostics, "Reading the enrollment token failed", err)
		return
	default:
		r.setStatus(&m, &out)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update is never reached with a change (every input replaces the token); it keeps the state.
func (r *enrollmentTokenResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var st enrollmentTokenResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &st)...)
}

// Delete ends the token if it is still unused, so a rotated or destroyed one cannot enroll a server afterwards.
func (r *enrollmentTokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m enrollmentTokenResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteEnrollmentTokenStatus, client.Params{"enrtoken": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Ending the enrollment token failed", err)
	}
}

func (r *enrollmentTokenResource) ImportState(_ context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.AddError("An enrollment token cannot be imported",
		"Unrent never returns a token again (it keeps only its hash), so an imported one would have no token, installer line or user_data. Create a new unrent_enrollment_token instead; an unused old one expires within 15 minutes.")
}

// enrollmentTokenUserData is the cloud-init script both forms of unrent_enrollment_token give.
func enrollmentTokenUserData(installCommand string) string {
	return "#!/bin/sh\n# Unrent: enroll this server (one-time token; an admin confirms it with a passkey)\nset -eu\n" + installCommand + "\n"
}
