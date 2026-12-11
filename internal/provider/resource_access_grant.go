package provider

// docs/members.md §4: unrent_access_grant, one member's role (and secrets level) in one project, environment, service
// or database, for good or until expires_at. A grant widens access, so creating it is a member request that an admin
// confirms with their own passkey in the console (the provider prints the page, waits up to approval_timeout and never
// confirms). Destroying it narrows access and applies at once. A grant that expired or was revoked elsewhere is gone,
// and the next plan creates it again (with an expires_at still in the future). Just-in-time access for oneself is an
// access request (`unrent members request-access`, MCP request_access), not Terraform.

import (
	"context"
	"time"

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

var grantIDRe = regexpMust(`^grt_[0-9a-f]{20}$`)

// grantAPI is the Grant component.
type grantAPI struct {
	ID        string  `json:"id"`
	ScopeKind string  `json:"scope_kind"`
	Scope     string  `json:"scope"`
	Role      string  `json:"role"`
	Secrets   string  `json:"secrets"`
	ExpiresAt *int64  `json:"expires_at"`
	Reason    *string `json:"reason"`
	GrantedBy string  `json:"granted_by"`
	CreatedAt int64   `json:"created_at"`
}

// memberAccessAPI is the MemberAccess component.
type memberAccessAPI struct {
	User         string     `json:"user"`
	Restricted   bool       `json:"restricted"`
	RestrictedAt *int64     `json:"restricted_at"`
	Grants       []grantAPI `json:"grants"`
}

func readMemberAccess(ctx context.Context, c *client.Client, user string) (*memberAccessAPI, error) {
	var out struct {
		Access memberAccessAPI `json:"access"`
	}
	if err := c.Get(ctx, client.OpGetMemberAccess, client.Params{"user": user}, nil, &out); err != nil {
		return nil, err
	}
	return &out.Access, nil
}

type accessGrantResource struct{ base }

func newAccessGrantResource() resource.Resource { return &accessGrantResource{} }

type accessGrantModel struct {
	ID        types.String `tfsdk:"id"`
	UserID    types.String `tfsdk:"user_id"`
	ScopeKind types.String `tfsdk:"scope_kind"`
	Scope     types.String `tfsdk:"scope"`
	Role      types.String `tfsdk:"role"`
	Secrets   types.String `tfsdk:"secrets"`
	ExpiresAt types.String `tfsdk:"expires_at"`
	Reason    types.String `tfsdk:"reason"`
	GrantedBy types.String `tfsdk:"granted_by"`
}

func (r *accessGrantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_grant"
}

func (r *accessGrantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A member's role in one project, environment, service or database (docs/members.md §4), for good or until `expires_at`. It is what a restricted member (`unrent_member.restricted`) may see and do; for other members it can raise their role there. A grant widens access, so creating it waits for an admin's passkey in the console: the provider prints the page and waits up to `approval_timeout`, and never confirms. Destroying it revokes it at once. Any change replaces it. Needs an org admin's token with the `manage` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The grant (`grt_…`).", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"user_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The member (`usr_…`).",
				Validators: []validator.String{stringvalidator.RegexMatches(memberUserIDRe, "a user id (usr_…)")}, PlanModifiers: replace,
			},
			"scope_kind": schema.StringAttribute{
				Required: true, MarkdownDescription: "`project`, `environment`, `service` or `database`.",
				Validators: []validator.String{stringvalidator.OneOf("project", "environment", "service", "database")}, PlanModifiers: replace,
			},
			"scope": schema.StringAttribute{
				Required: true, MarkdownDescription: "A project id (`prj_…`), an environment name, or `<environment>/<name>` for a service or database.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 104)}, PlanModifiers: replace,
			},
			"role": schema.StringAttribute{
				Required: true, MarkdownDescription: "`admin` (in a project or environment only), `developer` or `viewer`.",
				Validators: []validator.String{stringvalidator.OneOf("admin", "developer", "viewer")}, PlanModifiers: replace,
			},
			"secrets": schema.StringAttribute{
				Optional: true, Computed: true, MarkdownDescription: "What they may do with secrets there: `none`, `write` (set, never read) or `reveal`. Default: `write` for a developer or admin, `none` for a viewer (who can have nothing else).",
				Validators:    []validator.String{stringvalidator.OneOf("none", "write", "reveal")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()},
			},
			"expires_at": schema.StringAttribute{
				Optional: true, MarkdownDescription: "When the grant ends (RFC 3339, at most 366 days ahead). Unset: until revoked.",
				Validators: []validator.String{stringvalidator.RegexMatches(statusMaintenanceTimeRe, "an RFC 3339 time with seconds and a zone, e.g. 2027-03-01T00:00:00Z")}, PlanModifiers: replace,
			},
			"reason": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Why (at most 200 characters), shown to admins and in the audit log.",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 200)}, PlanModifiers: replace,
			},
			"granted_by": schema.StringAttribute{Computed: true, MarkdownDescription: "The admin who confirmed it.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		},
	}
}

// set copies the API's grant into the model. expires_at keeps the configured spelling of the same instant.
func (r *accessGrantResource) set(m *accessGrantModel, user string, g *grantAPI) {
	m.ID = types.StringValue(g.ID)
	m.UserID = types.StringValue(user)
	m.ScopeKind = types.StringValue(g.ScopeKind)
	m.Scope = types.StringValue(g.Scope)
	m.Role = types.StringValue(g.Role)
	m.Secrets = types.StringValue(g.Secrets)
	m.GrantedBy = types.StringValue(g.GrantedBy)
	if g.ExpiresAt == nil {
		m.ExpiresAt = types.StringNull()
	} else if t := time.UnixMilli(*g.ExpiresAt).UTC(); !sameInstant(m.ExpiresAt, t) {
		m.ExpiresAt = types.StringValue(t.Format(time.RFC3339))
	}
	if g.Reason != nil && !m.Reason.IsNull() {
		m.Reason = types.StringValue(*g.Reason)
	}
}

// sameInstant: v is an RFC 3339 time equal to t to the second.
func sameInstant(v types.String, t time.Time) bool {
	if !known(v) {
		return false
	}
	p, err := time.Parse(time.RFC3339, v.ValueString())
	return err == nil && p.Unix() == t.Unix()
}

func (r *accessGrantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m accessGrantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	user := m.UserID.ValueString()
	body := map[string]any{"scope_kind": m.ScopeKind.ValueString(), "scope": m.Scope.ValueString(), "role": m.Role.ValueString()}
	if known(m.Secrets) {
		body["secrets"] = m.Secrets.ValueString()
	}
	if known(m.ExpiresAt) {
		body["expires_at"] = m.ExpiresAt.ValueString()
	}
	if known(m.Reason) {
		body["reason"] = m.Reason.ValueString()
	}
	// MemberRequestAccepted: the grant itself is read back below once the request is confirmed.
	var out memberRequestAcceptedAPI
	_, err := r.c.Do(ctx, client.OpCreateMemberGrant, client.Params{"user": user}, body, &out)
	if err == nil && out.Request != nil {
		_, err = memberRequestWait(ctx, r.c, out.Request)
	}
	if err != nil {
		memberRequestFail(&resp.Diagnostics, "Granting access failed", err)
		return
	}
	// The grant is the member's one for this scope: read it back.
	acc, err := readMemberAccess(ctx, r.c, user)
	if err != nil {
		fail(&resp.Diagnostics, "Reading the grant failed", err)
		return
	}
	for i := range acc.Grants {
		if g := &acc.Grants[i]; g.ScopeKind == m.ScopeKind.ValueString() && g.Scope == m.Scope.ValueString() {
			r.set(&m, user, g)
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
	}
	resp.Diagnostics.AddError("Granting access failed", "the grant was confirmed but is not there now (it may have been revoked or expired already)")
}

func (r *accessGrantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m accessGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	user := m.UserID.ValueString()
	acc, err := readMemberAccess(ctx, r.c, user)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		fail(&resp.Diagnostics, "Reading the grant failed", err)
		return
	}
	for i := range acc.Grants {
		if g := &acc.Grants[i]; g.ID == m.ID.ValueString() {
			r.set(&m, user, g)
			resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
			return
		}
	}
	// Expired, revoked or replaced: gone.
	resp.State.RemoveResource(ctx)
}

func (r *accessGrantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every planned change replaces the grant; nothing is updated in place.
	var m accessGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete revokes the grant at once (narrowing access needs no passkey).
func (r *accessGrantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m accessGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.c.Do(ctx, client.OpDeleteMemberGrant, client.Params{"user": m.UserID.ValueString(), "grant": m.ID.ValueString()}, nil, nil)
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Revoking the grant failed", err)
	}
}

func (r *accessGrantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	p := splitID(req.ID, 2, "<user_id>/<grant_id>", &resp.Diagnostics)
	if p == nil {
		return
	}
	if !memberUserIDRe.MatchString(p[0]) || !grantIDRe.MatchString(p[1]) {
		resp.Diagnostics.AddError("Invalid import id", "expected usr_…/grt_…, got "+req.ID)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), p[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), p[1])...)
}
