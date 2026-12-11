package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_invitation, an emailed invitation to join the organisation with a role.
// In the console the inviting admin confirms an invitation with a passkey step-up; through the API it is created
// pending, as a request that an admin confirms with their passkey in the console, and only then is the invitation
// made and mailed (a single-use link, valid for 7 days, never returned). The provider waits as for any approval and
// never confirms. Once the person joins, the invitation stays in the state as accepted (manage their role with
// unrent_member); destroying a pending invitation revokes its link at once (that only takes access away).

import (
	"context"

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

var invitationIDRe = regexpMust(`^inv_[0-9a-z]{20}$`)

// invitationAPI is the Invitation component.
type invitationAPI struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	State     string `json:"state"`
	ExpiresAt int64  `json:"expires_at"`
	InvitedBy struct {
		ID string `json:"id"`
	} `json:"invited_by"`
}

type invitationResource struct{ base }

func newInvitationResource() resource.Resource { return &invitationResource{} }

type invitationModel struct {
	ID        types.String `tfsdk:"id"`
	Email     types.String `tfsdk:"email"`
	Role      types.String `tfsdk:"role"`
	State     types.String `tfsdk:"state"`
	ExpiresAt types.Int64  `tfsdk:"expires_at"`
	InvitedBy types.String `tfsdk:"invited_by"`
}

func (r *invitationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_invitation"
}

func (r *invitationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An emailed invitation to join the organisation with a role (`admin`, `developer` or `viewer`; ownership is never sent by email). It is created pending: an admin confirms it with their passkey in the console (the step-up the console asks of an inviting admin), and only then is it made and mailed; the provider prints the page and waits up to `approval_timeout`, and never confirms. Refused under SSO enforcement, for a member's address, an address already invited and at the member limit. After the person joins, `state` is `accepted` and their role is `unrent_member`'s. Destroying a pending invitation revokes its link. Needs an org admin's token with the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`inv_…`", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"email": schema.StringAttribute{
				Required: true, MarkdownDescription: "The address to invite (lower case).",
				Validators:    []validator.String{stringvalidator.RegexMatches(regexpMust(`^[a-z0-9.!#$%&'*+/=?^_`+"`"+`{|}~-]{1,64}@[a-z0-9.-]{1,253}\.[a-z]{2,63}$`), "a lower-case email address")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Required: true, MarkdownDescription: "`admin`, `developer` or `viewer`. A change makes a new invitation (the old link is revoked).",
				Validators:    []validator.String{stringvalidator.OneOf("admin", "developer", "viewer")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"state":      schema.StringAttribute{Computed: true, MarkdownDescription: "`pending`, `expired` or `accepted` (a revoked invitation leaves the state and is planned again)."},
			"expires_at": schema.Int64Attribute{Computed: true, MarkdownDescription: "When the link stops working (ms since the epoch)."},
			"invited_by": schema.StringAttribute{Computed: true, MarkdownDescription: "The admin who confirmed it with their passkey."},
		},
	}
}

func (r *invitationResource) setInvitation(m *invitationModel, a *invitationAPI) {
	m.ID = types.StringValue(a.ID)
	m.Email = types.StringValue(a.Email)
	m.Role = types.StringValue(a.Role)
	m.State = types.StringValue(a.State)
	m.ExpiresAt = types.Int64Value(a.ExpiresAt)
	m.InvitedBy = types.StringValue(a.InvitedBy.ID)
}

func (r *invitationResource) readInvitation(ctx context.Context, id string) (*invitationAPI, error) {
	var out struct {
		Invitation invitationAPI `json:"invitation"`
	}
	if err := r.c.Get(ctx, client.OpGetInvitation, client.Params{"invitation": id}, nil, &out); err != nil {
		return nil, err
	}
	return &out.Invitation, nil
}

func (r *invitationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m invitationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out memberRequestAcceptedAPI
	if _, err := r.c.Do(ctx, client.OpCreateInvitation, nil, map[string]any{"email": m.Email.ValueString(), "role": m.Role.ValueString()}, &out); err != nil {
		fail(&resp.Diagnostics, "Inviting "+m.Email.ValueString()+" failed", err)
		return
	}
	if out.Request == nil {
		resp.Diagnostics.AddError("Inviting "+m.Email.ValueString()+" failed", "the API did not answer with a request to confirm")
		return
	}
	result, err := memberRequestWait(ctx, r.c, out.Request)
	if err != nil {
		memberRequestFail(&resp.Diagnostics, "Inviting "+m.Email.ValueString()+" failed", err)
		return
	}
	inv, _ := result["invite"].(map[string]any)
	id, _ := inv["id"].(string)
	if !invitationIDRe.MatchString(id) {
		resp.Diagnostics.AddError("Inviting "+m.Email.ValueString()+" failed", "the confirmed request names no invitation")
		return
	}
	a, err := r.readInvitation(ctx, id)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the invitation failed", err)
		return
	}
	r.setInvitation(&m, a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *invitationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m invitationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	a, err := r.readInvitation(ctx, m.ID.ValueString())
	if client.IsNotFound(err) || (err == nil && a.State == "revoked") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the invitation failed", err)
		return
	}
	r.setInvitation(&m, a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Update has nothing to change: email and role replace the invitation.
func (r *invitationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m invitationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete revokes a pending (or expired) invitation's link; one that was accepted is the member's now (unrent_member).
func (r *invitationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m invitationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	a, err := r.readInvitation(ctx, m.ID.ValueString())
	if client.IsNotFound(err) || (err == nil && (a.State == "accepted" || a.State == "revoked")) {
		return
	}
	if err == nil {
		_, err = r.c.Do(ctx, client.OpRevokeInvitation, client.Params{"invitation": m.ID.ValueString()}, nil, nil)
	}
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Revoking the invitation failed", err)
	}
}

func (r *invitationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !invitationIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected inv_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
