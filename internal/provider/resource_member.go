package provider

// P22 D (docs/terraform-v2.md §3.D): unrent_member, the role and approver flag of someone who is already a member of
// the organisation, and their removal (destroy). Owner decision §7.1: all of it in Terraform, each change needing the
// approval it needs in the console. A token is not a passkey, so the API never changes a member on a token's word:
// every change answers 202 passkey_required with a request that an admin confirms with their own passkey in the
// console (an owner where ownership is involved); the console's own change then runs as that admin. The provider
// prints the page, waits for the request like any approval (approval_timeout) and never confirms it. The API refuses
// at once what the console would refuse (ownership by a non-owner, the last owner, an approver without a passkey,
// removing yourself), so nothing that cannot happen waits. An approver change then reaches every server as
// policy.approvers.set, which the current approvers approve with their passkeys.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"unrent.dev/terraform-provider-unrent/internal/client"
)

var memberUserIDRe = regexpMust(`^usr_[0-9a-z]{16,32}$`)

// memberAPI is the Member component.
type memberAPI struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Role       string `json:"role"`
	Approver   bool   `json:"approver"`
	HasPasskey bool   `json:"has_passkey"`
	// docs/members.md §2: active, or suspended (still a member; signed out and refused until reactivated).
	Status      string `json:"status"`
	SuspendedAt *int64 `json:"suspended_at"`
	// docs/members.md §3: sees and does nothing beyond their project roles and access grants.
	Restricted bool `json:"restricted"`
}

// memberStatus is the member's status; an API without suspension reports none, which is active.
func (a *memberAPI) memberStatus() string {
	if a.Status == "" {
		return "active"
	}
	return a.Status
}

// memberRequestAPI is the MemberRequest component.
type memberRequestAPI struct {
	ID          string         `json:"id"`
	Kind        string         `json:"kind"`
	Target      string         `json:"target"`
	State       string         `json:"state"`
	ExpiresAt   int64          `json:"expires_at"`
	Error       *string        `json:"error"`
	Result      map[string]any `json:"result"`
	ApproveURL  string         `json:"approve_url"`
	RequestedBy struct {
		Name string `json:"name"`
	} `json:"requested_by"`
}

// memberRequestAcceptedAPI is MemberRequestAccepted (202), or, for updateMember, the 200 answer with the member.
type memberRequestAcceptedAPI struct {
	Status  string            `json:"status"`
	Request *memberRequestAPI `json:"request"`
	Member  *memberAPI        `json:"member"`
}

// memberRequestError: a member request was not confirmed (in time, or at all), or the console refused it then.
type memberRequestError struct {
	Request memberRequestAPI
	Reason  string
}

func (e *memberRequestError) Error() string {
	if e.Request.State != "pending" && e.Request.State != "deciding" {
		return fmt.Sprintf("the change was not made: %s (request %s, %s). Apply again to ask again.", e.Reason, e.Request.ID, e.Request.ApproveURL)
	}
	return fmt.Sprintf("this change waits for an admin's passkey: %s. Confirm it at %s (request %s), then run apply again; the same request is waited for while it is open.", e.Reason, e.Request.ApproveURL, e.Request.ID)
}

// memberRequestWait waits for a member request (202 passkey_required) to be confirmed with a passkey in the console,
// up to the provider's approval_timeout, and returns what the console's change answered. It never confirms anything.
func memberRequestWait(ctx context.Context, c *client.Client, r *memberRequestAPI) (map[string]any, error) {
	return memberRequestPoll(ctx, c, r, client.OpGetMemberRequest, "request")
}

// memberRequestPoll is memberRequestWait for any request of this shape, read with `op` (its id in path parameter
// `param`): a member request, or a CI link's manage grant (P22 gaps: ci-manage, getCiManageRequest).
func memberRequestPoll(ctx context.Context, c *client.Client, r *memberRequestAPI, op client.Operation, param string) (map[string]any, error) {
	logf := func(f string, a ...any) {
		if c.Log != nil {
			c.Log(ctx, fmt.Sprintf(f, a...))
		}
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	poll := c.Poll
	if poll <= 0 {
		poll = 3 * time.Second
	}
	timeout := c.ApprovalTimeout
	logf("%s %s needs an admin's passkey: open %s and confirm it (request %s); waiting up to %s", r.Kind, r.Target, r.ApproveURL, r.ID, timeout)
	if timeout <= 0 {
		return nil, &memberRequestError{Request: *r, Reason: "not confirmed yet (approval_timeout is 0: the provider does not wait)"}
	}
	deadline := now().Add(timeout)
	cur := *r
	for first := true; ; first = false {
		switch cur.State {
		case "done":
			logf("%s %s confirmed", cur.Kind, cur.Target)
			return cur.Result, nil
		case "failed":
			why := "the console refused it when it was confirmed"
			if cur.Error != nil {
				why += ": " + *cur.Error
			}
			return nil, &memberRequestError{Request: cur, Reason: why}
		case "dismissed", "expired":
			return nil, &memberRequestError{Request: cur, Reason: "the request was " + cur.State + " (apply again to ask again)"}
		}
		if !now().Before(deadline) {
			return nil, &memberRequestError{Request: cur, Reason: fmt.Sprintf("not confirmed within %s; it keeps waiting in the console", timeout)}
		}
		var err error
		if first {
			// Asked again while it waits, it may be confirmed already: look once before sleeping.
		} else if c.Sleep != nil {
			err = c.Sleep(ctx, poll)
		} else {
			t := time.NewTimer(poll)
			select {
			case <-ctx.Done():
				err = ctx.Err()
			case <-t.C:
			}
			t.Stop()
		}
		if err != nil {
			return nil, err
		}
		var out struct {
			Request memberRequestAPI `json:"request"`
		}
		if err := c.Get(ctx, op, client.Params{param: cur.ID}, nil, &out); err != nil {
			return nil, err
		}
		cur = out.Request
	}
}

// memberRequestFail reports a member request that was not confirmed, with where to confirm it.
func memberRequestFail(diags interface{ AddError(string, string) }, summary string, err error) {
	var me *memberRequestError
	if errors.As(err, &me) {
		diags.AddError("Passkey required: "+summary, me.Error())
		return
	}
	diags.AddError(summary, err.Error())
}

type memberResource struct{ base }

func newMemberResource() resource.Resource { return &memberResource{} }

type memberResourceModel struct {
	ID         types.String `tfsdk:"id"`
	UserID     types.String `tfsdk:"user_id"`
	Role       types.String `tfsdk:"role"`
	Approver   types.Bool   `tfsdk:"approver"`
	Name       types.String `tfsdk:"name"`
	Email      types.String `tfsdk:"email"`
	HasPasskey types.Bool   `tfsdk:"has_passkey"`
	Status     types.String `tfsdk:"status"`
	Reason     types.String `tfsdk:"reason"`
	Restricted types.Bool   `tfsdk:"restricted"`
}

func (r *memberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_member"
}

func (r *memberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The role and approver flag of someone who is already a member of the organisation (invite people with `unrent_invitation`). Destroying it removes them from the organisation. Every change waits for an admin's passkey in the console, as in the console itself (an owner's where ownership is involved): the provider prints the page and waits up to `approval_timeout`, and never confirms. Refused at once, as in the console: ownership granted or taken by a non-owner, demoting or removing the last owner, an approver without a registered passkey, removing yourself. An approver change then reaches every server as `policy.approvers.set`, approved by the current approvers. `status = \"suspended\"` suspends them (docs/members.md §2): they keep their membership, role and project roles, every session ends and every token of theirs is refused until `status = \"active\"` reactivates them; that too waits for a passkey (an owner's for an owner). Needs an org admin's token with the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The member's user id.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"user_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The member (`usr_…`; the `unrent_members` data source lists them).",
				Validators:    []validator.String{stringvalidator.RegexMatches(memberUserIDRe, "a user id (usr_…)")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "`owner`, `admin`, `developer` or `viewer`. Unset: left as it is.",
				Validators:    []validator.String{stringvalidator.OneOf("owner", "admin", "developer", "viewer")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"approver": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Approves destructive and policy jobs with their passkey. They need a registered passkey first. Unset: left as it is.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"name":        schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"email":       schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"has_passkey": schema.BoolAttribute{Computed: true, MarkdownDescription: "They have a registered passkey (needed to be an approver)."},
			"status": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "`active` or `suspended`. A suspended member is signed out and refused everywhere (console, API, CLI, MCP, CI) until reactivated, and keeps their role, project roles and tokens for then. Unset: left as it is.",
				Validators:    []validator.String{stringvalidator.OneOf("active", "suspended")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"restricted": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "A restricted member (developer or viewer only) sees and does nothing beyond their project roles and `unrent_access_grant`s (docs/members.md §3). Restricting applies at once; lifting the restriction widens access, so it waits for an admin's passkey. Unset: left as it is.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"reason": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Why they are suspended (at most 200 characters), shown to admins and in the audit log. Sent only when suspending.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 200)},
			},
		},
	}
}

func (r *memberResource) setMember(m *memberResourceModel, a *memberAPI) {
	m.ID = types.StringValue(a.ID)
	m.UserID = types.StringValue(a.ID)
	m.Role = types.StringValue(a.Role)
	m.Approver = types.BoolValue(a.Approver)
	m.Name = types.StringValue(a.Name)
	m.Email = types.StringValue(a.Email)
	m.HasPasskey = types.BoolValue(a.HasPasskey)
	m.Status = types.StringValue(a.memberStatus())
	m.Restricted = types.BoolValue(a.Restricted)
}

func (r *memberResource) readMember(ctx context.Context, user string) (*memberAPI, error) {
	var out struct {
		Member memberAPI `json:"member"`
	}
	if err := r.c.Get(ctx, client.OpGetMember, client.Params{"user": user}, nil, &out); err != nil {
		return nil, err
	}
	return &out.Member, nil
}

// apply asks for the planned role, approver flag, restriction and status (only what differs) and waits for each
// passkey. Status is its own request (docs/members.md §2): a suspended member's role cannot change, so reactivating
// comes before a role or approver change and suspending after it. A restricted member is a developer or viewer and
// never an approver (§3), so lifting a restriction comes before the role change and restricting after it.
func (r *memberResource) apply(ctx context.Context, m *memberResourceModel) error {
	user := m.UserID.ValueString()
	cur, err := r.readMember(ctx, user)
	if err != nil {
		if client.IsNotFound(err) {
			return errorf("%s is not a member of the organisation: invite them with unrent_invitation first", user)
		}
		return err
	}
	want := ""
	if known(m.Status) && m.Status.ValueString() != cur.memberStatus() {
		want = m.Status.ValueString()
	}
	if want == "active" {
		if cur, err = r.change(ctx, user, map[string]any{"status": "active"}); err != nil {
			return err
		}
	}
	restrict := known(m.Restricted) && m.Restricted.ValueBool() != cur.Restricted
	if restrict && !m.Restricted.ValueBool() {
		if cur, err = r.restrict(ctx, user, false); err != nil {
			return err
		}
	}
	body := map[string]any{}
	if known(m.Role) && m.Role.ValueString() != cur.Role {
		body["role"] = m.Role.ValueString()
	}
	if known(m.Approver) && m.Approver.ValueBool() != cur.Approver {
		body["approver"] = m.Approver.ValueBool()
	}
	if len(body) > 0 {
		if cur, err = r.change(ctx, user, body); err != nil {
			return err
		}
	}
	if restrict && m.Restricted.ValueBool() {
		if cur, err = r.restrict(ctx, user, true); err != nil {
			return err
		}
	}
	if want == "suspended" {
		body := map[string]any{"status": "suspended"}
		if known(m.Reason) {
			body["reason"] = m.Reason.ValueString()
		}
		if cur, err = r.change(ctx, user, body); err != nil {
			return err
		}
	}
	r.setMember(m, cur)
	return nil
}

// change asks for one change of the member, waits for the passkey and reads the member again.
func (r *memberResource) change(ctx context.Context, user string, body map[string]any) (*memberAPI, error) {
	var out memberRequestAcceptedAPI
	if _, err := r.c.Do(ctx, client.OpUpdateMember, client.Params{"user": user}, body, &out); err != nil {
		return nil, err
	}
	if out.Request != nil {
		if _, err := memberRequestWait(ctx, r.c, out.Request); err != nil {
			return nil, err
		}
	}
	return r.readMember(ctx, user)
}

// restrict restricts the member at once, or asks to lift the restriction and waits for the passkey; then reads them.
func (r *memberResource) restrict(ctx context.Context, user string, on bool) (*memberAPI, error) {
	var out memberRequestAcceptedAPI
	if _, err := r.c.Do(ctx, client.OpSetMemberRestriction, client.Params{"user": user}, map[string]any{"restricted": on}, &out); err != nil {
		return nil, err
	}
	if out.Request != nil {
		if _, err := memberRequestWait(ctx, r.c, out.Request); err != nil {
			return nil, err
		}
	}
	return r.readMember(ctx, user)
}

func (r *memberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m memberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		memberRequestFail(&resp.Diagnostics, "Changing the member failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *memberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m memberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	user := m.UserID.ValueString()
	if user == "" {
		user = m.ID.ValueString()
	}
	cur, err := r.readMember(ctx, user)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the member failed", err)
		return
	}
	r.setMember(&m, cur)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *memberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m memberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.apply(ctx, &m); err != nil {
		memberRequestFail(&resp.Diagnostics, "Changing the member failed", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete removes the member from the organisation, once an admin confirms it with their passkey.
func (r *memberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m memberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out memberRequestAcceptedAPI
	_, err := r.c.Do(ctx, client.OpRemoveMember, client.Params{"user": m.UserID.ValueString()}, nil, &out)
	if client.IsNotFound(err) {
		return
	}
	if err == nil && out.Request != nil {
		_, err = memberRequestWait(ctx, r.c, out.Request)
	}
	if err != nil {
		memberRequestFail(&resp.Diagnostics, "Removing the member failed", err)
	}
}

func (r *memberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !memberUserIDRe.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "expected usr_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), req.ID)...)
}
