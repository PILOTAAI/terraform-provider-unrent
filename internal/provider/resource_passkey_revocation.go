package provider

// docs/members.md §6: unrent_passkey_revocation, one member's passkey no longer accepted in this organisation (a lost
// or shared device). Passkeys belong to people, not organisations, so nothing is deleted: the organisation stops
// accepting it for sign-in, sessions opened with it and approvals. Revoking from a token could lock people out, so
// both creating (revoke) and destroying (restore) are member requests that an admin confirms with their own passkey in
// the console; the provider prints the page, waits up to approval_timeout and never confirms. The API refuses at once
// what the console refuses: your own passkey, an owner's by a non-owner, the last working passkey of the last owner.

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

var credentialIDRe = regexpMust(`^[A-Za-z0-9_-]{16,}$`)

// memberPasskeyAPI is the MemberPasskey component.
type memberPasskeyAPI struct {
	ID         string `json:"id"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt *int64 `json:"last_used_at"`
	BackedUp   bool   `json:"backed_up"`
	Revoked    *struct {
		At     int64   `json:"at"`
		By     string  `json:"by"`
		Reason *string `json:"reason"`
	} `json:"revoked"`
}

func readMemberPasskeys(ctx context.Context, c *client.Client, user string) ([]memberPasskeyAPI, error) {
	var out struct {
		Passkeys []memberPasskeyAPI `json:"passkeys"`
	}
	if err := c.Get(ctx, client.OpListMemberPasskeys, client.Params{"user": user}, nil, &out); err != nil {
		return nil, err
	}
	return out.Passkeys, nil
}

type passkeyRevocationResource struct{ base }

func newPasskeyRevocationResource() resource.Resource { return &passkeyRevocationResource{} }

type passkeyRevocationModel struct {
	ID           types.String `tfsdk:"id"`
	UserID       types.String `tfsdk:"user_id"`
	CredentialID types.String `tfsdk:"credential_id"`
	Reason       types.String `tfsdk:"reason"`
	RevokedBy    types.String `tfsdk:"revoked_by"`
}

func (r *passkeyRevocationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_passkey_revocation"
}

func (r *passkeyRevocationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A member's passkey that this organisation no longer accepts (docs/members.md §6): not for signing in, not for sessions opened with it, not for approvals. The passkey itself is the person's and is not deleted. Creating it (revoke) and destroying it (restore) each wait for an admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms. Refused at once: your own passkey, an owner's passkey by a non-owner, and the last working passkey of the last owner who has one. The `unrent_member_access` data source lists a member's passkeys. Needs an org admin's token with the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`<user_id>/<credential_id>`.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"user_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The member (`usr_…`).",
				Validators: []validator.String{stringvalidator.RegexMatches(memberUserIDRe, "a user id (usr_…)")}, PlanModifiers: replace,
			},
			"credential_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The passkey's credential id (base64url), as `unrent_member_access` lists it.",
				Validators: []validator.String{stringvalidator.RegexMatches(credentialIDRe, "a base64url credential id"), stringvalidator.LengthAtMost(1400)}, PlanModifiers: replace,
			},
			"reason": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Why (at most 200 characters), shown to admins and in the audit log.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 200)}, PlanModifiers: replace,
			},
			"revoked_by": schema.StringAttribute{Computed: true, MarkdownDescription: "The admin who confirmed it.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

// change asks to revoke or restore the passkey and waits for an admin's passkey.
func (r *passkeyRevocationResource) change(ctx context.Context, m *passkeyRevocationModel, op client.Operation, body any) error {
	var out memberRequestAcceptedAPI
	_, err := r.c.Do(ctx, op, client.Params{"user": m.UserID.ValueString(), "credential": m.CredentialID.ValueString()}, body, &out)
	if err == nil && out.Request != nil {
		_, err = memberRequestWait(ctx, r.c, out.Request)
	}
	return err
}

// find reads the member's passkey: nil when it is gone.
func (r *passkeyRevocationResource) find(ctx context.Context, m *passkeyRevocationModel) (*memberPasskeyAPI, error) {
	keys, err := readMemberPasskeys(ctx, r.c, m.UserID.ValueString())
	if err != nil {
		if client.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	for i := range keys {
		if keys[i].ID == m.CredentialID.ValueString() {
			return &keys[i], nil
		}
	}
	return nil, nil
}

func (r *passkeyRevocationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m passkeyRevocationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{}
	if known(m.Reason) {
		body["reason"] = m.Reason.ValueString()
	}
	if err := r.change(ctx, &m, client.OpRevokeMemberPasskey, body); err != nil {
		memberRequestFail(&resp.Diagnostics, "Revoking the passkey failed", err)
		return
	}
	k, err := r.find(ctx, &m)
	if err != nil || k == nil || k.Revoked == nil {
		resp.Diagnostics.AddError("Revoking the passkey failed", "the revocation was confirmed but the passkey does not show as revoked now")
		return
	}
	m.ID = types.StringValue(m.UserID.ValueString() + "/" + m.CredentialID.ValueString())
	m.RevokedBy = types.StringValue(k.Revoked.By)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *passkeyRevocationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m passkeyRevocationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.find(ctx, &m)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the passkey failed", err)
		return
	}
	// Restored, or the person deleted the passkey: nothing is revoked any more.
	if k == nil || k.Revoked == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m.ID = types.StringValue(m.UserID.ValueString() + "/" + m.CredentialID.ValueString())
	m.RevokedBy = types.StringValue(k.Revoked.By)
	if k.Revoked.Reason != nil && !m.Reason.IsNull() {
		m.Reason = types.StringValue(*k.Revoked.Reason)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *passkeyRevocationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every planned change replaces it; nothing is updated in place.
	var m passkeyRevocationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete restores the passkey, once an admin confirms it with their passkey.
func (r *passkeyRevocationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m passkeyRevocationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if k, err := r.find(ctx, &m); err == nil && (k == nil || k.Revoked == nil) {
		return
	}
	if err := r.change(ctx, &m, client.OpRestoreMemberPasskey, nil); err != nil && !client.IsNotFound(err) {
		memberRequestFail(&resp.Diagnostics, "Restoring the passkey failed", err)
	}
}

func (r *passkeyRevocationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<user_id>/<credential_id>", &resp.Diagnostics)
	if p == nil {
		return
	}
	if !memberUserIDRe.MatchString(p[0]) || !credentialIDRe.MatchString(p[1]) {
		resp.Diagnostics.AddError("Invalid import id", "expected usr_…/<credential id>, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("credential_id"), p[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
